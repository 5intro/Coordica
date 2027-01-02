// Package runner owns local execution, leases and durable handoffs. Authority
// and integration remain with the center's versioned API.
package runner

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"coordica/internal/agent"
	"coordica/internal/apiclient"
	"coordica/internal/domain"
	"coordica/internal/filelock"
	"coordica/internal/gitops"
	"coordica/internal/localfile"
	"coordica/internal/nodedelivery"
	"coordica/internal/selfupdate"
)

type Config struct {
	PRInspectionRepository string             `json:"pr_inspection_repository,omitempty"`
	PRInspectionTokenFile  string             `json:"pr_inspection_token_file,omitempty"`
	NodeDeliveryRepository string             `json:"node_delivery_repository,omitempty"`
	NodeDeliveryTokenFile  string             `json:"node_delivery_token_file,omitempty"`
	HTTPSProxy             string             `json:"https_proxy,omitempty"`
	CenterURL              string             `json:"center_url"`
	Relay                  *RelayRoute        `json:"relay,omitempty"`
	DataDir                string             `json:"data_dir"`
	Name                   string             `json:"name"`
	TLSCA                  string             `json:"tls_ca"`
	RuntimePath            string             `json:"runtime_path,omitempty"`
	ConsoleListen          string             `json:"console_listen,omitempty"`
	NodeID                 string             `json:"node_id"`
	Token                  string             `json:"token"`
	Capacity               int                `json:"capacity"`
	Executables            map[string]string  `json:"executables,omitempty"`
	Tools                  []agent.Definition `json:"tools,omitempty"`
	PollInterval           time.Duration      `json:"poll_interval,omitempty"`
}
type Runner struct {
	prPatrolSupported         atomic.Bool
	prViewerSupported         atomic.Bool
	codexObservedPath         string
	codexObservedAvailable    bool
	codexObservedFileStamp    string
	reprobeAfterFailure       atomic.Bool
	formalHoldWriteFailed     atomic.Bool
	formalRunning             atomic.Bool
	formalRuntimeDirty        atomic.Bool
	runtimeIdentitySupported  atomic.Bool
	codexDiagnosticsSupported atomic.Bool
	codexDiagnosticMu         sync.Mutex
	formalState               formalDiagnosticState
	deliveryOutcomeSupported  atomic.Bool
	dshCLI                    dshCLIState

	preflightUnknown  bool
	preflightRunning  bool
	preflightDone     chan executionPreflightResult
	preflightWorkers  sync.WaitGroup
	windowsPreflight  bool
	preflight         func(context.Context, agent.Request) agent.ExecutionPreflight
	preflightCache    map[string]cachedExecutionPreflight
	preflightReceipts []domain.ExecutionPreflightReceipt
	// OnEvent may be set before Run to connect diagnostics to a local UI.
	// The default emits concise local stderr logs; callbacks must return promptly.
	OnEvent           func(Event)
	ReportRuntimeInfo bool
	// OnReady is an optional trusted startup permit before ordinary admission.
	OnReady func(context.Context) error
	// LocalAdmission is a trusted in-process policy for the embedded Center node only.
	// Presence and existing receipt recovery must continue while it is false.
	LocalAdmission func(context.Context) bool
	maintenance    chan maintenanceRequest
	formalRequests chan formalDiagnosticRequest
	// DSHAssignment runs only an explicitly configured DSH implementation
	// after this Runner has claimed it and prepared its original workspace.
	DSHAssignment func(context.Context, domain.Assignment, agent.Request) (agent.Result, error)
	// DSHWorkbenchResume runs one explicitly requested pilot action before
	// ordinary admission. The idle flag includes unresolved spool records.
	DSHWorkbenchResume   func(context.Context, bool) (bool, error)
	DSHFollowupExecution bool
	config               Config
	http                 *http.Client
	relayAPI             *apiclient.Client
	base                 *url.URL
	git                  *gitops.Client
	registry             *agent.Registry
	execute              func(context.Context, agent.Request, func(agent.Event)) (agent.Result, error)
	readReviewInput      func(context.Context, domain.Assignment, string) (string, error)
	fixedMaterialDigest  func(context.Context, string, gitops.OID) (string, error)
	mu                   sync.Mutex
	active               map[string]bool
	logMu                sync.Mutex
	lastLog              map[string]string
}

type Event struct {
	Time   time.Time `json:"time"`
	Kind   string    `json:"kind"`
	RunID  string    `json:"run_id,omitempty"`
	Detail string    `json:"detail"`
}

func (r *Runner) report(kind, runID, detail string) {
	detail = r.safeText(detail)
	r.logMu.Lock()
	defer r.logMu.Unlock()
	key := kind + ":" + runID
	if r.lastLog[key] == detail {
		return
	}
	r.lastLog[key] = detail
	event := Event{Time: time.Now().UTC(), Kind: kind, RunID: runID, Detail: detail}
	if r.OnEvent != nil {
		r.OnEvent(event)
	} else {
		log.Printf("runner %s run=%s %s", kind, runID, detail)
	}
}

func New(config Config) (*Runner, error) {
	if err := ValidateHTTPSProxy(config.HTTPSProxy); err != nil {
		return nil, err
	}
	if config.DataDir == "" {
		return nil, errors.New("runner data directory is required")
	}
	var err error
	config.DataDir, err = filepath.Abs(config.DataDir)
	if err != nil {
		return nil, err
	}
	if config.Capacity == 0 {
		config.Capacity = 2
	}
	if config.Capacity < 1 || config.Capacity > 2 {
		return nil, errors.New("Runner capacity must be 1 or 2")
	}
	if config.Name == "" {
		config.Name, _ = os.Hostname()
	}
	if config.PollInterval <= 0 {
		config.PollInterval = time.Second
	}
	if config.Executables == nil {
		config.Executables = map[string]string{}
	}
	registry, err := LocalRegistry(config.Tools)
	if err != nil {
		return nil, err
	}
	config.Executables, err = NormalizeExecutables(registry, config.Executables)
	if err != nil {
		return nil, err
	}
	client, base, api, err := runnerClients(config)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Join(config.DataDir, "spool"), 0700); err != nil {
		return nil, err
	}
	if err = localfile.Protect(config.DataDir); err != nil {
		return nil, err
	}
	if err = localfile.Protect(filepath.Join(config.DataDir, "spool")); err != nil {
		return nil, err
	}
	r := &Runner{
		config: config, http: client, base: base, relayAPI: api,
		git: gitops.New("git"), registry: registry, execute: registry.Execute,
		active: map[string]bool{}, lastLog: map[string]string{}, maintenance: make(chan maintenanceRequest), formalRequests: make(chan formalDiagnosticRequest),
	}
	r.readReviewInput = r.reviewInput
	r.fixedMaterialDigest = r.git.MaterializedDigest
	r.windowsPreflight = localWindowsPreflight()
	r.preflight = registry.Preflight
	r.preflightCache = map[string]cachedExecutionPreflight{}
	r.preflightDone = make(chan executionPreflightResult, 1)
	r.initDSHCLI()
	return r, nil
}
func (r *Runner) Config() Config { return r.config }
func (r *Runner) capabilities(ctx context.Context) []domain.Capability {
	all := r.registry.Discover(ctx, r.config.Executables)
	for _, cap := range all {
		if cap.Tool == "dsh" {
			r.observedDSH(cap)
		}
	}
	return r.domainCapabilities(all)
}
func (r *Runner) domainCapabilities(all []agent.Capability) []domain.Capability {
	var result []domain.Capability
	for _, cap := range all {
		tool := cap.Tool
		if tool == "codex" {
			if r.windowsPreflight {
				r.recordCodexDiscovery(cap)
			}
			r.codexObservedPath = cap.Executable
			r.codexObservedAvailable = cap.Available
			r.codexObservedFileStamp = codexFileStamp(cap.Executable)
			if runtime.GOOS == "windows" {
				if cap.DiscoveryTreeUnknown {
					r.preflightUnknown = true
					_ = writePrivateJSON(filepath.Join(r.config.DataDir, "preflight-unknown.json"), struct {
						Code string `json:"code"`
					}{"codex_discovery_stop_unknown"})
				}
				cap.Detail = codexSafeDiscoveryDetail(cap)
				cap.Version = safeDSHVersion(cap.Version)
			}
		}
		if tool == "dsh" {
			cap.Version = safeDSHVersion(cap.Version)
			cap.Detail = cap.DiscoveryCode
			cap.Approvals = ""
		}
		r.report("capability", tool, fmt.Sprintf("available=%t version=%s verified=%t %s; %s", cap.Available, cap.Version, cap.Verified, cap.Detail, cap.Approvals))
		result = append(result, domain.Capability{Tool: cap.Tool, Version: cap.Version, Installed: cap.Installed, Available: cap.Available, Structured: cap.Structured, Protocol: cap.Protocol, Review: cap.Review, ReadOnly: cap.ReadOnly, Resume: cap.Resume, Cancel: cap.Cancel, Detail: cap.Detail + "; " + cap.Approvals})
		if tool == "dsh" {
			result[len(result)-1].ExecutableSource = cap.ExecutableSource
			result[len(result)-1].DiscoveryCode = cap.DiscoveryCode
			result[len(result)-1].Detail = cap.DiscoveryCode
		}
		result[len(result)-1].ModelDiscovery = cap.ModelDiscovery
		result[len(result)-1].DSHWorkbenchResume = cap.Tool == "dsh" && r.DSHWorkbenchResume != nil
		result[len(result)-1].DSHFollowupPreparation = result[len(result)-1].DSHWorkbenchResume
		result[len(result)-1].DSHFollowupExecution = result[len(result)-1].DSHWorkbenchResume && r.DSHFollowupExecution
		for _, model := range cap.Models {
			result[len(result)-1].Models = append(result[len(result)-1].Models, domain.ModelOption{ID: model.ID, Name: model.Name, ReasoningEfforts: append([]string{}, model.ReasoningEfforts...), DefaultReasoningEffort: model.DefaultReasoningEffort})
		}
	}
	return result
}
func (r *Runner) Register(ctx context.Context, code string) error {
	unlock, err := filelock.Acquire(filepath.Join(r.config.DataDir, "runner.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	// Only a readable direct registration can be replaced by another direct
	// pairing. A read error leaves the prior node and its transport unknown.
	if prior, err := Load(r.config.DataDir); !os.IsNotExist(err) && (err != nil || r.config.Relay != nil || prior.Relay != nil) {
		return errors.New("Runner directory already has a registration or cannot be checked; use the original runner command or a new directory")
	}
	// A pending claim belongs to the original registration, even if no
	// assignment has reached this machine yet. Never spend a new code on it.
	if err := r.maintenanceReady(); err != nil {
		return fmt.Errorf("cannot pair over unresolved Runner state: %w", err)
	}
	request := domain.RegisterRequest{Code: code, Name: r.config.Name, Platform: runtime.GOOS + "/" + runtime.GOARCH, Capacity: r.config.Capacity, Capabilities: r.capabilities(ctx)}
	var response domain.RegisterResponse
	if _, err = r.json(ctx, "POST", "/api/v1/runner/register", "", request, &response); err != nil {
		return err
	}
	if response.NodeID == "" || response.Token == "" {
		return errors.New("center returned incomplete node identity")
	}
	r.config.NodeID, r.config.Token = response.NodeID, response.Token
	r.relayAPI = nil // Any API created before registration has no node token.
	return writePrivateJSON(filepath.Join(r.config.DataDir, "runner.json"), r.config)
}

// Run resumes pending handoffs before accepting work, and waits for local
// workers to stop on cancellation. Closing the browser has no effect on it.
func (r *Runner) Run(ctx context.Context) error {
	if r.config.NodeID == "" || r.config.Token == "" {
		return errors.New("Runner must be paired first")
	}
	unlock, err := filelock.Acquire(filepath.Join(r.config.DataDir, "runner.lock"))
	if err != nil {
		return fmt.Errorf("Runner directory is already in use: %w", err)
	}
	defer unlock()
	if err = r.recoverRecords(ctx); err != nil {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			return nil
		}
		r.report("recovery.failed", "", shortDetail(err))
		return err
	}
	if r.OnReady != nil {
		if err = r.OnReady(ctx); err != nil {
			return err
		}
	}
	var workers sync.WaitGroup
	var nextDeliveryPoll, nextStopPoll, nextRuntimeReport time.Time
	var runtimeReportRunning atomic.Bool
	var prPatrolRunning atomic.Bool
	var nextPRPatrol time.Time
	var reportPending bool
	ctx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		workers.Wait()
		r.preflightWorkers.Wait()
		r.formalState.workers.Wait()
		r.dshCLI.workers.Wait()
		if r.dshCLI.probing {
			<-r.dshCLI.done
			r.dshCLI.probing = false
		}
		r.dshCLI.cached = nil
		r.dshCLI.due = time.Time{}
		r.setDSHCanConfigure(false)
		if r.preflightRunning {
			done := <-r.preflightDone
			r.preflightRunning = false
			if done.result.Applicable && !done.result.TreeStopped {
				r.preflightUnknown = true
			}
		}
		r.preflightCache = map[string]cachedExecutionPreflight{}
	}()
	for {
		if ctx.Err() != nil {
			return nil
		}
		select {
		case req := <-r.maintenance:
			if r.decideMaintenance(req) {
				return nil
			}
		case req := <-r.dshCLI.requests:
			r.decideDSHCLIChange(req)
		case req := <-r.formalRequests:
			r.decideFormalDiagnostic(ctx, req)
		default:
		}
		if unknown := r.flush(ctx); len(unknown) > 0 && time.Now().After(nextStopPoll) {
			r.refreshStopConfirmations(ctx, unknown)
			nextStopPoll = time.Now().Add(5 * time.Second)
		}
		deliveryUnsettled, deliveryErr := r.flushNodeDelivery(ctx)
		if deliveryErr != nil {
			r.report("node_delivery.handoff_pending", "", "节点交付原回执等待确认")
		}
		count, err := r.occupiedSlots()
		if err != nil {
			r.report("spool.capacity_failed", "", shortDetail(err))
			return err
		}
		// Presence describes the Runner, not a free execution slot. Uncertain
		// recovery records retain capacity without hiding this live process.
		unsettledBeforeProbe, err := r.hasUnsettledHandoff()
		if err != nil {
			return err
		}
		_, dshMarkerErr := os.Lstat(filepath.Join(r.config.DataDir, DSHWorkbenchResumeMarker))
		if r.reprobeAfterFailure.Swap(false) {
			clear(r.preflightCache)
			reportPending = true
		}
		idle := count == 0 && !deliveryUnsettled && !unsettledBeforeProbe && errors.Is(dshMarkerErr, os.ErrNotExist)
		capabilities := r.runnerCapabilities(ctx, idle)
		admit := r.LocalAdmission == nil || r.LocalAdmission(ctx)
		_, pendingClaimErr := os.Lstat(filepath.Join(r.config.DataDir, "claim.json"))
		pendingClaim := pendingClaimErr == nil
		if pendingClaimErr != nil && !errors.Is(pendingClaimErr, os.ErrNotExist) {
			return pendingClaimErr
		}
		r.preflightReceipts = r.collectExecutionPreflights(ctx, capabilities, admit && idle && !r.dshProbeBlocksAdmission())
		r.setDSHCanConfigure(idle && !r.dshProbeBlocksAdmission() && r.maintenanceReady() == nil)
		// Even if connectivity returns after the probe, the Center must
		// observe pending before it can accept another positive receipt.
		if reportPending {
			r.preflightReceipts = nil
		}
		presenceErr := r.presence(ctx, capabilities)
		// Supplemental telemetry never changes the negotiated presence or
		// claim digest. Only an authenticated successful presence advertising the
		// separate endpoint enables it; legacy centers receive no extra calls.
		if presenceErr == nil && r.ReportRuntimeInfo && r.windowsPreflight && r.runtimeIdentitySupported.Load() && !runtimeReportRunning.Load() && (time.Now().After(nextRuntimeReport) || r.formalRuntimeDirty.Load()) {
			runtimeReportRunning.Store(true)
			r.formalRuntimeDirty.Swap(false)
			nextRuntimeReport = time.Now().Add(5 * time.Minute)
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer runtimeReportRunning.Store(false)
				reportCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
				defer cancel()
				report := selfupdate.RuntimeReport(reportCtx)
				report.Formal = r.formalEvidence()
				if r.codexDiagnosticsSupported.Load() {
					report.CodexDiagnostics = r.codexDiagnostics()
				}
				sendCtx, stop := context.WithTimeout(ctx, 5*time.Second)
				defer stop()
				_, _ = r.json(sendCtx, "POST", "/api/v1/runner/runtime-identity", "", report, nil)
			}()
		}
		if presenceErr == nil && r.prPatrolSupported.Load() && time.Now().After(nextPRPatrol) {
			nextPRPatrol = time.Now().Add(30 * time.Second)
			r.startPRPatrol(ctx, &workers, &prPatrolRunning)
		}
		pendingOnly := reportPending
		reportPending = presenceErr != nil && (reportPending || r.preflightRunning)
		if presenceErr != nil {
			// Once the local caller has requested shutdown, a racing remote
			// error (including a late auth response) must not turn that stop
			// into an execution failure. Live revocation still terminates.
			if ctx.Err() != nil {
				return nil
			}
			r.report("presence.failed", "", shortDetail(presenceErr))
			var remote *apiError
			if errors.As(presenceErr, &remote) && (remote.Status == 401 || remote.Status == 403) {
				return presenceErr
			}
		}
		// A worker can finish with an unacknowledged handoff during tool
		// discovery or presence. Check the durable state after both calls.
		unsettled, err := r.hasUnsettledHandoff()
		if err != nil {
			r.report("recovery.failed", "", shortDetail(err))
			return err
		}
		if (admit || pendingClaim) && presenceErr == nil && !pendingOnly && !r.dshProbeBlocksAdmission() && !r.preflightBlocked() && !unsettled && !deliveryUnsettled && count < r.config.Capacity && !r.dshWorkbenchBlocksClaim(ctx, count == 0) {
			if admit && r.deliveryRepository() != "" && time.Now().After(nextDeliveryPoll) {
				nextDeliveryPoll = time.Now().Add(5 * time.Second)
				if r.startNodeDelivery(ctx, &workers) {
					continue
				}
			}
			if runtime.GOOS == "windows" && r.codexObservedAvailable && !pendingClaim {
				current := r.registry.ResolveLocalExecutableContext(ctx, "codex", r.config.Executables["codex"], true)
				if current.Path == "" || !strings.EqualFold(current.Path, r.codexObservedPath) || codexFileStamp(current.Path) != r.codexObservedFileStamp {
					// Invalidate old process evidence before a fresh claim.
					clear(r.preflightCache)
					r.preflightReceipts = nil
					if current.TreeUnknown {
						r.preflightUnknown = true
						_ = writePrivateJSON(filepath.Join(r.config.DataDir, "preflight-unknown.json"), struct {
							Code string `json:"code"`
						}{"codex_package_query_stop_unknown"})
					}
					// The next idle poll gets current discovery, catalog and
					// per-role isolation evidence. Do not mutate an existing claim.
					continue
				}
			}
			assignment, clock, err := r.claim(ctx, capabilities)
			if err != nil {
				// Preserve any uncertain durable claim request on shutdown.
				// A successful assignment still follows the normal spool path.
				if ctx.Err() != nil {
					return nil
				}
				r.report("claim.failed", "", shortDetail(err))
				var remote *apiError
				if errors.As(err, &remote) && (remote.Status == 401 || remote.Status == 403) {
					return err
				}
			}
			if err == nil && assignment != nil {
				if assignment.Run.ID == "" || assignment.Run.Generation <= 0 || assignment.Run.NodeID != r.config.NodeID {
					return errors.New("invalid or foreign assignment")
				}
				if assignment.Run.Kind != "implement" && assignment.Run.Kind != "review" {
					return errors.New("unsupported assignment role")
				}
				if _, e := os.Stat(r.spoolPath(assignment.Run.ID)); e == nil {
					os.Remove(filepath.Join(r.config.DataDir, "claim.json"))
					continue
				} else if !errors.Is(e, os.ErrNotExist) {
					return e
				}
				record := spool{ScopeHandoffVersion: 1, Assignment: *assignment, Key: randomKey(), StartedAt: time.Now(), WorkDir: AssignmentWorkspace(r.config.DataDir, assignment.Run.ID)}
				if err = writePrivateJSON(r.spoolPath(assignment.Run.ID), record); err != nil {
					return err
				}
				os.Remove(filepath.Join(r.config.DataDir, "claim.json"))
				r.mu.Lock()
				already := r.active[assignment.Run.ID]
				r.active[assignment.Run.ID] = true
				r.mu.Unlock()
				if !already {
					r.report("run.assigned", assignment.Run.ID, assignment.Run.Kind+"/"+assignment.Run.Tool)
					workers.Add(1)
					go func() {
						defer workers.Done()
						defer func() { r.mu.Lock(); delete(r.active, record.Assignment.Run.ID); r.mu.Unlock() }()
						r.perform(ctx, record, clock)
					}()
				}
			} else if err == nil {
				os.Remove(filepath.Join(r.config.DataDir, "claim.json"))
			}
		}
		timer := time.NewTimer(r.config.PollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case req := <-r.maintenance:
			timer.Stop()
			if r.decideMaintenance(req) {
				return nil
			}
		case req := <-r.dshCLI.requests:
			timer.Stop()
			r.decideDSHCLIChange(req)
		case req := <-r.formalRequests:
			timer.Stop()
			r.decideFormalDiagnostic(ctx, req)
		case <-timer.C:
		}
	}
}

func (r *Runner) pendingClaim(ctx context.Context, capabilities []domain.Capability) (claimPending, error) {
	path := filepath.Join(r.config.DataDir, "claim.json")
	var pending claimPending
	if err := readJSON(path, &pending); errors.Is(err, os.ErrNotExist) {
		pending = claimPending{Key: randomKey(), Request: domain.ClaimRequest{ReviewContractVersion: domain.ReviewContractVersion, ProgressVersion: domain.ProgressVersion, Capabilities: capabilities,
			AssignmentContextVersion: domain.AssignmentContextVersion, ExecutionIntentVersion: domain.ExecutionIntentVersion, NodeDeliveryRepository: r.deliveryRepository(), NodeCenterMergeVersion: r.nodeCenterMergeVersion(), ScopeContinuationVersion: 1, FixedHandoffVersion: domain.FixedHandoffVersion}}
		if r.deliveryOutcomeSupported.Load() {
			pending.Request.DeliveryOutcomeVersion = domain.DeliveryOutcomeContractVersion
		}
		r.attachExecutionPreflight(&pending.Request)
		if err := writePrivateJSON(path, pending); err != nil {
			return claimPending{}, err
		}
	} else if err != nil {
		return claimPending{}, err
	}
	return pending, nil
}

func (r *Runner) presence(ctx context.Context, capabilities []domain.Capability) error {
	// Presence uses current cached discovery, independently of durable claims.
	// It never creates claim.json while recovery holds every execution slot.
	request := domain.ClaimRequest{ReviewContractVersion: domain.ReviewContractVersion, ProgressVersion: domain.ProgressVersion, Capabilities: capabilities, AssignmentContextVersion: domain.AssignmentContextVersion,
		ExecutionIntentVersion: domain.ExecutionIntentVersion, NodeDeliveryRepository: r.deliveryRepository(), NodeCenterMergeVersion: r.nodeCenterMergeVersion(), ScopeContinuationVersion: 1, FixedHandoffVersion: domain.FixedHandoffVersion}
	r.attachExecutionPreflight(&request)
	// An old-compatible authenticated heartbeat discovers capability on first
	// connection. Before a fresh v1 claim, commit a second presence containing
	// the exact same version and capability payload: Windows compares their
	// full digests. Reconnect to a legacy Center reverts only presence, never
	// an existing durable claim.
	supportedPreviously := r.deliveryOutcomeSupported.Load()
	if supportedPreviously {
		request.DeliveryOutcomeVersion = domain.DeliveryOutcomeContractVersion
	}
	send := func() (bool, error) {
		var reply deliveryPresenceReply
		clock, err := r.json(ctx, "POST", "/api/v1/runner/presence", "", request, &reply)
		r.runtimeIdentitySupported.Store(err == nil && clock.RuntimeIdentitySupported)
		r.codexDiagnosticsSupported.Store(err == nil && clock.CodexDiagnosticsSupported)
		r.prPatrolSupported.Store(err == nil && clock.PRPatrolSupported)
		r.prViewerSupported.Store(err == nil && clock.PRViewerSupported)
		return err == nil && reply.supported(), err
	}
	supported, err := send()
	if request.DeliveryOutcomeVersion != 0 && (err == nil && !supported || deliveryPresenceUnknown(err)) {
		request.DeliveryOutcomeVersion = 0
		supported, err = send()
	}
	if err == nil && supported && request.DeliveryOutcomeVersion == 0 {
		request.DeliveryOutcomeVersion = domain.DeliveryOutcomeContractVersion
		supported, err = send()
		if err == nil && !supported || deliveryPresenceUnknown(err) {
			request.DeliveryOutcomeVersion = 0
			_, err = send()
			supported = false
		}
	}
	r.deliveryOutcomeSupported.Store(err == nil && supported && request.DeliveryOutcomeVersion == domain.DeliveryOutcomeContractVersion)
	if err != nil {
		return r.legacyPresence(ctx, capabilities, err)
	}
	return nil
}

func (r *Runner) claim(ctx context.Context, capabilities []domain.Capability) (*domain.Assignment, responseClock, error) {
	pending, err := r.pendingClaim(ctx, capabilities)
	if err != nil {
		return nil, responseClock{}, err
	}
	var assignment *domain.Assignment
	clock, err := r.json(ctx, "POST", "/api/v1/runner/claim", pending.Key, pending.Request, &assignment)
	return assignment, clock, err
}

func (r *Runner) recoverRecords(ctx context.Context) error {
	entries, err := os.ReadDir(filepath.Join(r.config.DataDir, "spool"))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(r.config.DataDir, "spool", entry.Name())
		var record spool
		if err := readJSON(path, &record); err != nil {
			return fmt.Errorf("cannot recover handoff %s: %w", entry.Name(), err)
		}
		if record.Intent != nil {
			// This receipt already contains an actual stopped-tree observation.
			// Replay it before Complete rather than replacing it with PID inference.
			continue
		}
		if record.Request != nil {
			if record.Acknowledged && record.Request.Quiescent {
				// A durable local stop observation remains valid even if the
				// center lost its acknowledgement during restore. Replay the
				// original completion; do not downgrade it from a PID check.
				record.Acknowledged = false
				if err := writePrivateJSON(path, record); err != nil {
					return err
				}
			}
			if !record.Acknowledged {
				continue
			}
		}
		stopped, err := r.awaitRecoveryRead(ctx, record.Assignment.Run)
		if err != nil {
			return fmt.Errorf("cannot reconcile previous run: %w", err)
		}
		if stopped {
			if err := os.Remove(path); err != nil {
				return err
			}
			continue
		}
		quiet, err := recordedTreeQuiescent(record.PID)
		if err != nil {
			quiet = false
		}
		request := domain.CompleteRequest{Generation: record.Assignment.Run.Generation, Status: "stopped", Detail: "Runner restarted; preserved workspace and reconciled prior process", Quiescent: quiet, DeliveryOutcome: deliveryReportRestart(record.Assignment.Run, quiet)}
		if !quiet {
			request.Detail = "Runner restarted; prior process quiescence cannot be confirmed"
			r.report("recovery.process_unknown", record.Assignment.Run.ID, request.Detail)
		}
		record.Key = randomKey()
		record.Request = &request
		record.Acknowledged = false
		if err := writePrivateJSON(path, record); err != nil {
			return err
		}
	}
	r.flush(ctx)
	return nil
}

// A crashed run with unknown quiescence still consumes a local execution
// slot. Reporting it terminal to the center does not make a possibly live
// process disappear, and must not permit a third local agent.
func (r *Runner) occupiedSlots() (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := len(r.active)
	if !r.active["node-delivery"] {
		uncertain, err := nodedelivery.UncertainLocalTest(r.config.DataDir)
		if err != nil {
			return 0, err
		}
		if uncertain {
			count = r.config.Capacity
		}
	}
	entries, err := os.ReadDir(filepath.Join(r.config.DataDir, "spool"))
	if err != nil {
		return count, err
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		var record spool
		if err := readJSON(filepath.Join(r.config.DataDir, "spool", entry.Name()), &record); err != nil {
			return count, err
		}
		if !r.active[record.Assignment.Run.ID] && ((record.Request != nil && !record.Request.Quiescent) || (record.Request == nil && record.Intent != nil && !record.Intent.Completion.Quiescent)) {
			count++
		}
	}
	return count, nil
}

func (r *Runner) flush(ctx context.Context) []domain.Run {
	var unknown []domain.Run
	entries, err := os.ReadDir(filepath.Join(r.config.DataDir, "spool"))
	if err != nil {
		r.report("spool.read_failed", "", shortDetail(err))
		return nil
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		var record spool
		path := filepath.Join(r.config.DataDir, "spool", entry.Name())
		if err := readJSON(path, &record); err != nil {
			r.report("spool.invalid", entry.Name(), shortDetail(err))
			continue
		}
		if record.Request == nil && record.Intent == nil {
			continue
		}
		r.mu.Lock()
		active := r.active[record.Assignment.Run.ID]
		r.mu.Unlock()
		if active {
			continue
		}
		if record.Acknowledged {
			if record.Request.Quiescent {
				continue
			}
			var confirmed bool
			record, confirmed, err = r.recheckStopped(path, record)
			if err != nil {
				r.report("recovery.process_unknown", record.Assignment.Run.ID, shortDetail(err))
				if runtime.GOOS == "windows" || record.PID <= 0 {
					unknown = append(unknown, record.Assignment.Run)
				}
				continue
			}
			if !confirmed {
				continue
			}
			r.report("recovery.process_stopped", record.Assignment.Run.ID, "recorded process group is now stopped; preserved workspace")
		}
		if err := r.deliver(ctx, record); err != nil {
			r.report("handoff.pending", record.Assignment.Run.ID, shortDetail(err))
		}
	}
	return unknown
}
func (r *Runner) deliver(ctx context.Context, record spool) error {
	if record.Intent != nil && record.Request == nil {
		if err := r.attemptIntent(ctx, &record); err != nil {
			return err
		}
		if !record.Intent.Settled {
			return errors.New("native intent receipt still pending")
		}
		record.Request = &record.Intent.Completion
		if err := writePrivateJSON(r.spoolPath(record.Assignment.Run.ID), record); err != nil {
			return err
		}
	}
	if record.Request == nil {
		return errors.New("handoff has no fixed completion request")
	}
	if err := r.prepareStoppedScope(ctx, &record); err != nil {
		return err
	}
	if !record.CompletionAttempted {
		record.CompletionAttempted = true
		if err := writePrivateJSON(r.spoolPath(record.Assignment.Run.ID), record); err != nil {
			return err
		}
	}
	var remote domain.Run
	_, err := r.json(ctx, "POST", "/api/v1/runs/"+record.Assignment.Run.ID+"/complete", record.Key, record.Request, &remote)
	if err != nil {
		return err
	}
	if remote.ID != record.Assignment.Run.ID || remote.Generation != record.Assignment.Run.Generation {
		return errors.New("completion acknowledgement names another Run")
	}
	if r.windowsPreflight && (record.Request.ExecutionFailureCode == "command_denied" || record.Request.ExecutionFailureCode == "environment_unready") {
		// A worker hands off to the admission loop without mutating its cache.
		r.reprobeAfterFailure.Store(true)
	}
	preservation := record.Request.ScopePreservation
	if preservation == nil {
		preservation = record.LateScopePreservation
	}
	if err = r.attachScopePreservation(ctx, record.Assignment.Run, remote, preservation); err != nil {
		return err
	}
	if record.Request.Quiescent {
		r.report("handoff.acknowledged", record.Assignment.Run.ID, "state="+remote.State)
		// Slot and handoff scans hold mu from directory listing through read.
		r.mu.Lock()
		defer r.mu.Unlock()
		return os.Remove(r.spoolPath(record.Assignment.Run.ID))
	}
	record.Acknowledged = true
	return writePrivateJSON(r.spoolPath(record.Assignment.Run.ID), record)
}

// Local file identity is never sent to Center; it retires stale admission
// proof if a trusted executable was replaced at an otherwise unchanged path.
func codexFileStamp(path string) string {
	if path == "" {
		return ""
	}
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
	}
	return ""
}
func codexSafeDiscoveryDetail(cap agent.Capability) string {
	sources := map[string]string{"appx_store": "Microsoft Store 当前用户包", "signed_path": "已验签独立 CLI", "explicit": "本机指定启动入口", "path": "待核实 PATH 入口"}
	codes := map[string]string{"ready": "版本已检测", "entry_not_found": "程序未安装或未发现", "explicit_unavailable": "原配置路径失效", "script_target_unavailable": "启动脚本内部固定目标失效，需本机迁移", "package_query_failed": "本机包注册查询失败", "package_identity_unverified": "包身份未核实", "package_identity_ambiguous": "包身份不唯一", "package_target_unavailable": "包内 CLI 目标未就绪", "codex_source_unverified": "未核实独立 CLI 来源，请本机明确选择", "version_failed": "版本检测失败", "path_unsupported": "路径或来源不支持"}
	src := sources[cap.ExecutableSource]
	if src == "" {
		src = "未确认来源"
	}
	code := codes[cap.DiscoveryCode]
	if code == "" {
		code = "发现未完成"
	}
	if cap.DesktopVersion != "" && len(cap.DesktopVersion) < 40 && strings.IndexFunc(cap.DesktopVersion, func(ch rune) bool { return !(ch >= '0' && ch <= '9' || ch == '.') }) < 0 {
		src += "，桌面版本 " + cap.DesktopVersion
	}
	return "Codex " + src + " · " + code + " · 基础隔离和正式执行另行核验"
}
