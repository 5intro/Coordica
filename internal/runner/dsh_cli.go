package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"coordica/internal/agent"
	"coordica/internal/domain"
)

type dshCLIChange struct {
	ctx        context.Context
	executable string
	result     chan dshCLIChangeResult
}
type dshCLIChangeResult struct {
	status domain.LocalDSHCLIStatus
	err    error
}
type dshCLIState struct {
	resolve  func(string) agent.LocalExecutableResolution
	mu       sync.RWMutex // console reads only this copy, never the mutable executable map
	view     domain.LocalDSHCLIStatus
	requests chan dshCLIChange
	async    bool
	probing  bool // serial admission loop owns worker lifecycle
	unknown  bool
	due      time.Time
	cached   *agent.Capability
	probe    func(context.Context, string) agent.Capability
	done     chan agent.Capability
	workers  sync.WaitGroup
}

func (r *Runner) initDSHCLI() {
	r.dshCLI.requests = make(chan dshCLIChange)
	r.dshCLI.done = make(chan agent.Capability, 1)
	r.dshCLI.view = domain.LocalDSHCLIStatus{Override: r.config.Executables["dsh"], Status: "pending"}
	r.dshCLI.probe = func(ctx context.Context, explicit string) agent.Capability {
		return r.registry.DiscoverTool(ctx, "dsh", explicit)
	}
	r.dshCLI.async = localWindowsPreflight()
	r.dshCLI.resolve = func(explicit string) agent.LocalExecutableResolution {
		return r.registry.ResolveLocalExecutable("dsh", explicit)
	}
}

// DSHCLIStatus never starts a process and never returns the paired credential,
// environment, or other executable paths. Only the loopback console uses it.
func (r *Runner) DSHCLIStatus() domain.LocalDSHCLIStatus {
	r.dshCLI.mu.RLock()
	defer r.dshCLI.mu.RUnlock()
	return r.dshCLI.view
}
func (r *Runner) publishDSHView(view domain.LocalDSHCLIStatus) {
	r.dshCLI.mu.Lock()
	defer r.dshCLI.mu.Unlock()
	r.dshCLI.view = view
}
func (r *Runner) setDSHCanConfigure(allowed bool) {
	r.dshCLI.mu.Lock()
	defer r.dshCLI.mu.Unlock()
	r.dshCLI.view.CanConfigure = allowed
}
func (r *Runner) RequestDSHCLIChange(ctx context.Context, executable string) (domain.LocalDSHCLIStatus, error) {
	if len(executable) > 4096 || strings.IndexFunc(executable, unicode.IsControl) >= 0 || executable != "" && !filepath.IsAbs(executable) {
		return domain.LocalDSHCLIStatus{}, domain.Fail("invalid_input", "请选择本机绝对路径，或明确清空使用 PATH")
	}
	if r.dshCLI.requests == nil {
		return domain.LocalDSHCLIStatus{}, domain.Fail("conflict", "Runner 本机配置不可用")
	}
	req := dshCLIChange{ctx: ctx, executable: executable, result: make(chan dshCLIChangeResult, 1)}
	select {
	case <-ctx.Done():
		return domain.LocalDSHCLIStatus{}, ctx.Err()
	case r.dshCLI.requests <- req:
	}
	// Once accepted, the admission loop returns the exact decision. Do not
	// report cancellation while a local configuration write may have completed.
	result := <-req.result
	return result.status, result.err
}
func (r *Runner) decideDSHCLIChange(req dshCLIChange) {
	if err := req.ctx.Err(); err != nil {
		req.result <- dshCLIChangeResult{err: err}
		return
	}
	if err := r.maintenanceReady(); err != nil || r.dshCLI.probing || r.dshProbeUnknown() {
		req.result <- dshCLIChangeResult{err: domain.Fail("conflict", "本机执行或原回执尚未静止，暂不能更改 CLI")}
		return
	}
	// Preserve every persisted field other than the selected DSH override.
	// Refuse if pairing/transport or DSH setting changed outside this process.
	disk, err := Load(r.config.DataDir)
	if err != nil || disk.NodeID != r.config.NodeID || disk.Token != r.config.Token || disk.CenterURL != r.config.CenterURL ||
		disk.TLSCA != r.config.TLSCA || !reflect.DeepEqual(disk.Relay, r.config.Relay) ||
		disk.Executables["dsh"] != r.config.Executables["dsh"] {
		req.result <- dshCLIChangeResult{err: domain.Fail("conflict", "本机配置已变化或不可读取，请核对原身份后重新启动")}
		return
	}
	if disk.Executables == nil {
		disk.Executables = map[string]string{}
	}
	if req.executable == "" {
		delete(disk.Executables, "dsh")
	} else {
		disk.Executables["dsh"] = req.executable
	}
	if err = writePrivateJSON(filepath.Join(r.config.DataDir, "runner.json"), disk); err != nil {
		req.result <- dshCLIChangeResult{err: domain.Fail("conflict", "本机 CLI 配置写入未确认；请核对读回后重新启动")}
		return
	}
	next := make(map[string]string, len(r.config.Executables)+1)
	for k, v := range r.config.Executables {
		next[k] = v
	}
	if req.executable == "" {
		delete(next, "dsh")
	} else {
		next["dsh"] = req.executable
	}
	r.config.Executables = next
	r.dshCLI.cached = nil
	r.dshCLI.due = time.Time{}
	view := domain.LocalDSHCLIStatus{Override: req.executable, Status: "pending", CanConfigure: false}
	r.publishDSHView(view)
	req.result <- dshCLIChangeResult{status: view}
}

func (r *Runner) observedDSH(cap agent.Capability) {
	view := domain.LocalDSHCLIStatus{Override: r.config.Executables["dsh"], ResolvedPath: cap.Executable, Source: cap.ExecutableSource, Code: cap.DiscoveryCode, Status: "unavailable"}
	if cap.Available && (cap.DiscoveryCode == "ready" || cap.DiscoveryCode == "startup_environment_stale") {
		view.Status = "ready"
	}
	r.publishDSHView(view)
}

func (r *Runner) dshProbeUnknown() bool {
	if r.dshCLI.unknown {
		return true
	}
	_, err := os.Lstat(filepath.Join(r.config.DataDir, "dsh-discovery-unknown.json"))
	return !errors.Is(err, os.ErrNotExist)
}
func (r *Runner) dshProbeBlocksAdmission() bool { return r.dshCLI.probing || r.dshProbeUnknown() }

// Only Windows opts into a separate bounded DSH discovery worker. Idle
// maintenance requests can invalidate the cache without spawning a process
// in the HTTP handler; normal presence remains responsive.
func (r *Runner) runnerCapabilities(ctx context.Context, idle bool) []domain.Capability {
	if !r.dshCLI.async {
		return r.capabilities(ctx)
	}
	finished := false
	if r.dshCLI.probing {
		select {
		case cap := <-r.dshCLI.done:
			r.dshCLI.probing = false
			finished = true
			if r.dshProbeUnknown() {
				r.dshCLI.unknown = true
				r.dshCLI.cached = nil
			} else {
				r.dshCLI.cached = &cap
				ttl := 30 * time.Second
				if cap.Available {
					ttl = 2 * time.Minute
				}
				r.dshCLI.due = time.Now().Add(ttl)
				r.observedDSH(cap)
			}
		default:
		}
	}
	if !r.dshCLI.probing && r.dshProbeUnknown() {
		r.publishDSHView(domain.LocalDSHCLIStatus{Override: r.config.Executables["dsh"], Status: "unavailable", Code: "probe_stop_unknown"})
		r.dshCLI.cached = nil
	}
	// A changed or expired report is withheld until its own probe finishes.
	if !r.dshCLI.probing && !finished && idle && !r.preflightBlocked() && !r.dshProbeUnknown() && time.Now().After(r.dshCLI.due) && ctx.Err() == nil {
		_, err := os.Lstat(filepath.Join(r.config.DataDir, "claim.json"))
		if errors.Is(err, os.ErrNotExist) {
			resolution := r.dshCLI.resolve(r.config.Executables["dsh"])
			if resolution.Path == "" || (resolution.Code != "ready" && resolution.Code != "startup_environment_stale") {
				// Exact missing/unsupported resolution involves no process. Keep
				// the proof-specific error and do not delay unrelated claims.
				cap := agent.Capability{Tool: "dsh", Executable: resolution.Path, ExecutableSource: resolution.Source, DiscoveryCode: resolution.Code, ModelDiscovery: "unavailable"}
				r.dshCLI.cached = &cap
				r.dshCLI.due = time.Now().Add(30 * time.Second)
				r.observedDSH(cap)
				return r.domainCapabilities(append(r.registry.DiscoverExcept(ctx, r.config.Executables, "dsh"), cap))
			}
			r.dshCLI.probing = true
			r.dshCLI.cached = nil
			explicit := r.config.Executables["dsh"]
			r.publishDSHView(domain.LocalDSHCLIStatus{Override: explicit, Status: "pending"})
			r.dshCLI.workers.Add(1)
			go func() {
				defer r.dshCLI.workers.Done()
				probeCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
				defer cancel()
				marker := filepath.Join(r.config.DataDir, "dsh-discovery-unknown.json")
				if err := writePrivateJSON(marker, struct {
					Code string `json:"code"`
				}{Code: "probe_stop_unknown"}); err != nil {
					r.dshCLI.done <- agent.Capability{Tool: "dsh", DiscoveryCode: "probe_guard_failed"}
					return
				}
				cap := r.dshCLI.probe(probeCtx, explicit)
				if !cap.DiscoveryTreeUnknown {
					_ = os.Remove(marker)
				}
				r.dshCLI.done <- cap
			}()
		}
	}
	all := r.registry.DiscoverExcept(ctx, r.config.Executables, "dsh")
	if r.dshCLI.cached != nil && !r.dshProbeBlockedByExpiry() {
		all = append(all, *r.dshCLI.cached)
	} else if !r.dshCLI.probing && !r.dshProbeUnknown() {
		view := r.DSHCLIStatus()
		view.Status = "pending"
		view.Code = ""
		r.publishDSHView(view)
	}
	return r.domainCapabilities(all)
}
func (r *Runner) dshProbeBlockedByExpiry() bool {
	return time.Now().After(r.dshCLI.due) || r.dshProbeUnknown()
}

var dshVersionPattern = regexp.MustCompile(`^[vV]?[0-9]{1,8}\.[0-9]{1,8}(\.[0-9]{1,8})?([-+][a-zA-Z0-9.-]{1,40})?$`)

func safeDSHVersion(version string) string {
	for _, field := range strings.Fields(version) {
		if dshVersionPattern.MatchString(field) {
			return field
		}
	}
	return ""
}

// A legacy Center receives only compatible, non-executable presence data.
// Never use this projection to request a claim.
func legacyDSHCapabilities(caps []domain.Capability) []domain.Capability {
	copy := append([]domain.Capability(nil), caps...)
	for i := range copy {
		c := &copy[i]
		if c.Tool == "dsh" && (c.ExecutableSource != "" || c.DiscoveryCode != "") {
			c.ExecutableSource, c.DiscoveryCode = "", ""
			c.Available, c.Structured = false, false
			c.Models = nil
			c.ModelDiscovery = "unavailable"
		}
	}
	return copy
}
