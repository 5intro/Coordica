package runner

import (
	"context"
	"coordica/internal/networkconfig"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"

	"coordica/internal/agent"
	"coordica/internal/domain"
)

type cachedExecutionPreflight struct {
	receipt domain.ExecutionPreflightReceipt
	expires time.Time
}

type executionPreflightTarget struct {
	key, tool, role string
}
type executionPreflightResult struct {
	target executionPreflightTarget
	result agent.ExecutionPreflight
	// The outer admission loop ended. Its result must not become a
	// negative cached capability on a different admission context.
	callerInterrupted bool
}

// Evidence belongs to the observed executable/version and effective local
// configuration. Only the digest is retained in memory; environment values
// (including credential/proxy settings) never enter receipts or diagnostics.
func (r *Runner) preflightConfigKey(c domain.Capability, def agent.Definition, role string) string {
	h := sha256.New()
	env := os.Environ()
	sort.Strings(env)
	for _, value := range env {
		fmt.Fprintf(h, "%q;", value)
	}
	for _, component := range []networkconfig.Component{networkconfig.Model, networkconfig.Sandbox} {
		effective, err := networkconfig.ResolveLocal(component)
		if err != nil {
			fmt.Fprint(h, "invalid;")
			continue
		}
		b, _ := json.Marshal(effective)
		h.Write(b)
	}
	fmt.Fprintf(h, "%q;%q;%q;%q;%q;", c.Tool, c.Version, role, r.config.Executables[c.Tool], r.config.DataDir)
	resolution := r.registry.ResolveLocalExecutableContext(context.Background(), def.ID, r.config.Executables[c.Tool], false)
	if resolution.Path != "" {
		if info, err := os.Stat(resolution.Path); err == nil {
			fmt.Fprintf(h, "%q;%q;%d;%d", resolution.Path, resolution.DesktopVersion, info.Size(), info.ModTime().UnixNano())
		}
	} else {
		fmt.Fprintf(h, "%s;%s", resolution.Code, resolution.Source)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (r *Runner) preflightTargets(capabilities []domain.Capability) []executionPreflightTarget {
	var targets []executionPreflightTarget
	for _, c := range capabilities {
		def, ok := r.registry.Resolve(c.Tool)
		if !ok || def.Protocol != agent.ProtocolCodex || !c.Available {
			continue
		}
		for _, role := range []string{"implement", "review"} {
			if role == "review" && !c.Review {
				continue
			}
			targets = append(targets, executionPreflightTarget{key: r.preflightConfigKey(c, def, role), tool: c.Tool, role: role})
		}
	}
	return targets
}

// Called by the serial admission loop. Exactly one asynchronous disposable
// probe may run while no native work is active. Presence does not wait for
// it; a pending or expired role has no positive or negative receipt.
func (r *Runner) collectExecutionPreflights(ctx context.Context, capabilities []domain.Capability, idle bool) []domain.ExecutionPreflightReceipt {
	if !r.windowsPreflight {
		return nil
	}
	targets := r.preflightTargets(capabilities)
	keys := map[string]bool{}
	for _, target := range targets {
		keys[target.key] = true
	}
	for key := range r.preflightCache {
		if !keys[key] {
			delete(r.preflightCache, key)
		}
	}

	finished := false
	if r.preflightRunning {
		select {
		case done := <-r.preflightDone:
			r.preflightRunning = false
			finished = true
			if done.result.Applicable && !done.result.TreeStopped {
				r.preflightUnknown = true
			} else if !done.callerInterrupted && keys[done.target.key] && ctx.Err() == nil {
				result := done.result
				receipt := domain.ExecutionPreflightReceipt{Tool: done.target.tool, Role: done.target.role, Code: result.Code, Ready: result.Applicable && result.Ready && result.Code == "ready"}
				if result.ReadVerified {
					receipt.IsolationRead = result.ReadVerified
					receipt.IsolationWrite = result.WriteVerified
					receipt.IsolationReadOnly = result.ReadOnlyVerified
					receipt.ProxyInheritance = "mismatch"
					if result.ProxyInheritanceComplete {
						receipt.ProxyInheritance = "matches_presence"
					}
					receipt.NetworkState = result.NetworkState
				}
				if !receipt.Ready && (receipt.Code == "" || receipt.Code == "ready") {
					receipt.Code = "windows_execution_unready"
				}
				ttl := 15 * time.Second
				if receipt.Ready {
					ttl = 2 * time.Minute
				}
				r.preflightCache[done.target.key] = cachedExecutionPreflight{receipt: receipt, expires: time.Now().Add(ttl)}
				r.report("execution.preflight", done.target.tool+":"+done.target.role, receipt.Code)
			}
		default:
		}
	}
	if !r.preflightRunning && r.preflightBlocked() {
		r.report("execution.preflight", "", "前置隔离进程状态待核对，停止新领取")
		return nil
	}
	var results []domain.ExecutionPreflightReceipt
	var next *executionPreflightTarget
	// Prefer roles never sampled (or invalidated by configuration) over
	// expired negative receipts so a failing first role cannot starve others.
	best := 2
	for _, target := range targets {
		cached, ok := r.preflightCache[target.key]
		if ok && time.Now().Before(cached.expires) {
			receipt := cached.receipt
			if _, held := r.formalHold(target.role); held {
				receipt.Ready = false
				receipt.Code = "windows_execution_unready"
			}
			results = append(results, receipt)
			continue
		}
		priority := 1
		if !ok {
			priority = 0
		}
		if priority < best {
			copy := target
			next = &copy
			best = priority
		}
	}
	// Permit an admission attempt after each completed probe before a new
	// role begins. Never start with an unresolved admission receipt.
	_, pendingErr := os.Lstat(filepath.Join(r.config.DataDir, "claim.json"))
	if next != nil && idle && !finished && !r.preflightRunning && errors.Is(pendingErr, os.ErrNotExist) && ctx.Err() == nil {
		r.preflightRunning = true
		r.preflightWorkers.Add(1)
		target := *next
		go func() {
			defer r.preflightWorkers.Done()
			probeCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
			defer cancel()
			result := r.probeExecutionPreflight(probeCtx, target.tool, target.role)
			r.preflightDone <- executionPreflightResult{target: target, result: result, callerInterrupted: ctx.Err() != nil}
		}()
	}
	return results
}

func (r *Runner) probeExecutionPreflight(ctx context.Context, tool, role string) agent.ExecutionPreflight {
	// Match the real owned data root, representative path depth and non-ASCII
	// workspace name. Probe files are isolated from Run/spool history.
	parent := filepath.Join(r.config.DataDir, "runs")
	if err := os.MkdirAll(parent, 0700); err != nil {
		return agent.ExecutionPreflight{Applicable: true, TreeStopped: true, Code: "windows_execution_unready"}
	}
	dir, err := os.MkdirTemp(parent, "preflight-")
	if err != nil {
		return agent.ExecutionPreflight{Applicable: true, TreeStopped: true, Code: "windows_execution_unready"}
	}
	work := filepath.Join(dir, "工作区")
	if err := os.Mkdir(work, 0700); err != nil {
		_ = os.RemoveAll(dir)
		return agent.ExecutionPreflight{Applicable: true, TreeStopped: true, Code: "windows_execution_unready"}
	}
	marker := filepath.Join(r.config.DataDir, "preflight-unknown.json")
	if err := writePrivateJSON(marker, struct {
		Code      string `json:"code"`
		Workspace string `json:"workspace"`
	}{Code: "windows_execution_unready", Workspace: filepath.Base(dir)}); err != nil {
		_ = os.RemoveAll(dir)
		return agent.ExecutionPreflight{Applicable: true, Code: "windows_execution_unready"}
	}
	result := r.preflight(ctx, agent.Request{Tool: tool, Executable: r.config.Executables[tool], Role: role, WorkDir: work})
	if result.TreeStopped || !result.Applicable {
		_ = os.RemoveAll(dir)
		if err := os.Remove(marker); err != nil {
			return agent.ExecutionPreflight{Applicable: true, Code: "windows_execution_unready"}
		}
	}
	return result
}

func (r *Runner) attachExecutionPreflight(req *domain.ClaimRequest) {
	if r.windowsPreflight {
		req.ExecutionPreflightVersion = domain.ExecutionPreflightVersion
		req.ExecutionPreflights = append([]domain.ExecutionPreflightReceipt(nil), r.preflightReceipts...)
	}
}

func localWindowsPreflight() bool { return runtime.GOOS == "windows" }

// Unknown probe tree state is a separate persistent admission barrier. No
// ordinary launch or restart may clear it merely from a missing PID.
func (r *Runner) preflightBlocked() bool {
	if r.preflightUnknown || r.preflightRunning || r.reprobeAfterFailure.Load() || r.formalHoldWriteFailed.Load() || r.formalRunning.Load() {
		return true
	}
	_, err := os.Lstat(filepath.Join(r.config.DataDir, "preflight-unknown.json"))
	return !errors.Is(err, os.ErrNotExist)
}
