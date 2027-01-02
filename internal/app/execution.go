package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

func available(caps []domain.Capability, tool string) bool {
	for _, c := range caps {
		if c.Tool == tool && c.Available && c.Structured && c.Cancel {
			return true
		}
	}
	return false
}

func claimAuthority(a Actor) func(*store.Tx) error {
	return func(tx *store.Tx) error {
		if _, e := nodeConsoleActor(tx, a); e != nil {
			return e
		}
		return baselineGate(tx, nil, false)
	}
}

// A speculative fixed-review claim may fall through to ordinary work. The
// sentinel rolls back the whole transaction, including the idempotency key;
// it is never returned through the API.
var errNoFixedReview = errors.New("no eligible fixed review")

func (s *Service) Claim(ctx context.Context, a Actor, key string, req domain.ClaimRequest, base string) (json.RawMessage, error) {
	return s.claim(ctx, a, key, req, base, false)
}

func (s *Service) claim(ctx context.Context, a Actor, key string, req domain.ClaimRequest, base string, reviewOnly bool) (json.RawMessage, error) {
	if a.Role != "node" {
		return nil, domain.Fail("forbidden", "只有Runner可领取执行")
	}
	if err := domain.ValidateCapabilities(req.Capabilities); err != nil {
		return nil, err
	}
	if err := validatePreflights(req); err != nil {
		return nil, err
	}
	return s.mutateWithCheck(ctx, a, key, "run.claim", req, claimAuthority(a), func(tx *store.Tx) (any, error) {
		p, e := getProject(tx)
		if e != nil {
			return nil, e
		}
		settings, e := automation(tx)
		if e != nil {
			return nil, e
		}
		var n domain.Node
		if e = tx.Get("node", a.NodeID, &n); e != nil {
			return nil, e
		}
		if n.Revoked {
			return nil, domain.Fail("forbidden", "节点已撤销")
		}
		bound := false
		if windowsAdmissionNode(n) {
			var allowed bool
			bound, allowed, e = freshWindowsClaimPresence(tx, n, req, s.Now())
			if e != nil {
				return nil, e
			}
			if !allowed {
				// Seal this previously uncommitted key as null through the
				// existing idempotency transaction. Runner will discard the
				// pending request and re-probe. Never overwrite newer proof.
				return nil, nil
			}
		}
		if !bound {
			n.LastSeen = s.Now()
			n.Capabilities = req.Capabilities
			copyPreflightReceipt(&n, req)
			n.NodeDeliveryRepository = validDeliveryRepository(req.NodeDeliveryRepository)
			n.NodeCenterMergeVersion = validNodeCenterMergeVersion(req.NodeCenterMergeVersion)
			n.FixedHandoffVersion = req.FixedHandoffVersion
			if e = tx.Put("node", n.ID, n); e != nil {
				return nil, e
			}
		}
		blocked, e := unknownConsultation(tx)
		if e != nil {
			return nil, e
		}
		if blocked {
			return nil, nil
		}
		if p.Paused || n.Draining || n.DisabledNewWork {
			return nil, nil
		}
		runs, e := store.List[domain.Run](tx, "run")
		if e != nil {
			return nil, e
		}
		count := 0
		for _, r := range runs {
			if r.NodeID == n.ID && (active(r) || (r.State == "lost" && !r.Quiescent)) {
				count++
			}
		}
		held, err := hasDSHReservation(tx, dshFollowupSlot, n.ID)
		if err != nil {
			return nil, err
		}
		if held {
			count++
		}
		if count >= n.Capacity {
			return nil, nil
		}
		tasks, e := store.List[domain.Task](tx, "task")
		if e != nil {
			return nil, e
		}
		for _, t := range tasks {
			if reviewOnly && t.State != "awaiting_integration" {
				continue
			}
			shareOK, shareErr := shareClaimEligible(tx, t, n)
			if shareErr != nil {
				return nil, shareErr
			}
			if !shareOK {
				continue
			}

			if !assignmentContextCompatible(req, t) || !codexPilotClaimEligible(s.CodexPilotRouting, t, n.ID) {
				continue
			}
			if t.Verification != nil {
				continue
			} // program verification is claimed by the center verifier
			if t.ApprovedVersion == 0 || t.State == "cancelled" || t.State == "integrated" || t.CurrentRunID != "" {
				continue
			}
			// Only a system hold before the first execution can be released
			// automatically. A real failed/unknown Run, existing candidate,
			// continuation, or human pause still uses its existing recovery
			// contract. The normal claim transaction remains the only writer.
			preclaimRecovered := false
			if t.HoldReason != "" {
				preclaimRecovered = bound && automaticPreclaimRecovery(settings, t, n, runs)
				if !preclaimRecovered {
					continue
				}
				t.HoldReason = ""
			}
			deliveryResume := false
			if deliveryHolding(t) {
				if t.State != "ready" {
					continue
				}
				// Only the normal claim path supplies a freshly resolved target
				// branch. A real drift observed while the original node is
				// attempting its one-use grant invalidates that grant; do
				// not leave an approved task waiting indefinitely.
				o := t.DeliveryOutcome
				if o.ResumeAuthorized && o.ContinuationState == "ready" && o.OriginalNodeID == n.ID && o.ResumeMain != "" && o.ResumeMain != base {
					if _, valid := gitops.ParseOID(base); valid == nil {
						revokeUnusedDeliveryResume(&t)
						t.DeliveryOutcome.Reason = "授权后发现当前主干已变化；未启动续作，原快照保留，请重新核验"
						t.Version++
						if e = tx.Put("task", t.ID, t); e != nil {
							return nil, e
						}
						if e = s.audit(tx, a, "task.delivery_resume_main_drift", t.ID, "未领取的接续授权撤回；保留原固定材料"); e != nil {
							return nil, e
						}
						continue
					}
				}
				deliveryResume, e = claimDeliveryContinuation(tx, p, t, n, req, base, s.Now())
				if e != nil {
					return nil, e
				}
				if !deliveryResume {
					continue
				}
			}
			kind := "implement"
			tool := t.Tool
			priorFormal := latestFormalFailedRun(t, runs)
			if priorFormal != nil && (priorFormal.NodeID != n.ID || !receiptMatchesTask(*priorFormal, t, p)) {
				continue
			}
			// Explicit negative evidence from the designated host leaves no
			// Run and holds the exact task until fresh proof, with the narrow first-claim
			// automatic recovery above or explicit Owner resume.
			if t.State == "ready" && taskDirected(t) && explicitPreflightFailure(n, t.Tool, "implement") {
				if t.DevelopmentNodeID == "" {
					t.DevelopmentNodeID = n.ID
				}
				t.HoldReason = "execution_preflight_failed"
				t.Version++
				if e = tx.Put("task", t.ID, t); e != nil {
					return nil, e
				}
				if e = s.audit(tx, a, "task.preflight_failed", t.ID, "原开发节点预检失败，等待原机复检；符合首次自动恢复条件时可接单，否则由 Owner 恢复"); e != nil {
					return nil, e
				}
				continue
			}
			runBase := base
			fixedHandoffDigest := ""
			var candidate *domain.Candidate
			if t.State == "awaiting_integration" {
				var c domain.Candidate
				if t.CurrentCandidateID == "" {
					continue
				}
				if e = tx.Get("candidate", t.CurrentCandidateID, &c); e != nil {
					return nil, e
				}
				if c.State != "reviewing" || c.Review != nil || !candidateAuthority(tx, t, p, c) {
					continue
				}
				if c.ReviewRules != nil && req.ReviewContractVersion != domain.ReviewContractVersion {
					continue
				}
				effective, err := effectiveCandidatePublication(tx, p, c)
				if err != nil {
					return nil, err
				}
				if domain.GitHubPublication(effective) && (c.PullRequest == nil || c.PullRequest.State != "open" || c.PullRequest.Head != c.Commit || c.PullRequest.Base != c.Main || c.PullRequest.SyncError != "") {
					continue
				}
				kind = "review"
				runBase = c.Commit
				candidate = &c
				tool = ""
				for _, capability := range req.Capabilities {
					if priorFormal != nil && capability.Tool != priorFormal.Tool {
						continue
					}
					_, _, optionsValid := taskExecution(n, capability.Tool, settings)
					if optionsValid && capability.Tool != t.Tool && nodeAllows(n, capability.Tool, "review") && capability.Review && available(req.Capabilities, capability.Tool) && executionPreflightReady(n, capability.Tool, "review") {
						tool = capability.Tool
						break
					}
				}
				if tool == "" {
					for _, capability := range req.Capabilities {
						if priorFormal != nil && capability.Tool != priorFormal.Tool {
							continue
						}
						_, _, optionsValid := taskExecution(n, capability.Tool, settings)
						if optionsValid && capability.Tool == t.Tool && nodeAllows(n, capability.Tool, "review") && capability.Review && available(req.Capabilities, t.Tool) && executionPreflightReady(n, capability.Tool, "review") {
							tool = t.Tool
							break
						}
					}
				}
				if tool == "" {
					continue
				}
			} else if t.State != "ready" || !nodeDeliveryEligible(p, n) || domain.NodePublication(p) && !taskDirected(t) {
				continue
			} else if deliveryResume {
				runBase = t.DeliveryOutcome.Head
				fixedHandoffDigest = t.DeliveryOutcome.ResumeDigest
			} else if t.ScopeContinuation != nil {
				if req.ScopeContinuationVersion != 1 {
					continue
				}
				var old domain.Run
				if e = tx.Get("run", t.ScopeContinuation.OriginalRunID, &old); e != nil {
					return nil, e
				}
				if old.CandidateID != "" {
					candidate, e = scopeRepairCandidate(tx, t, p, old)
					if e == nil && runBase != candidate.Main {
						e = domain.Fail("conflict", "原修复候选的主线已变化，不能重放旧差异")
					}
					if e != nil {
						if problem, ok := e.(*domain.Error); ok {
							if e = s.blockTaskContext(tx, a, &t, problem); e != nil {
								return nil, e
							}
							continue
						}
						return nil, e
					}
					runBase = candidate.Commit
				}
			} else if t.Repairs > 0 {
				var blocked bool
				candidate, blocked, e = repairInputForClaim(s, tx, a, &t, p)
				if e != nil {
					return nil, e
				}
				if blocked {
					continue
				}
				if candidate != nil && candidate.Commit != "" {
					// A fixed cross-node handoff never silently follows a changed
					// main after confirmation; the Owner must reconcile the base.
					var handoff fixedHandoffInput
					if readErr := tx.Get("task_fixed_handoff_input", t.ID, &handoff); readErr == nil && handoff.Receipt.AuthorizationVersion == t.AuthorizationVersion && handoff.Receipt.CandidateID == candidate.ID {
						if req.FixedHandoffVersion != domain.FixedHandoffVersion || handoff.Receipt.MaterializedDigest == "" {
							continue
						}
						fixedHandoffDigest = handoff.Receipt.MaterializedDigest
						expected := handoff.Receipt.ConfirmedMain
						if expected == "" {
							expected = candidate.Main
						}
						if runBase != expected {
							if e = s.blockTaskContext(tx, a, &t, domain.Fail("candidate_changed", "交接确认后的主干已变化，保留原候选并等待核对")); e != nil {
								return nil, e
							}
							continue
						}
						pending, err := fixedHandoffReviewPending(tx, t.ID)
						if err != nil {
							return nil, err
						}
						if pending {
							continue
						}
					} else if readErr != nil && !errors.Is(readErr, domain.ErrNotFound) {
						return nil, readErr
					}
					runBase = candidate.Commit
				}
			}
			{
				if err := goalGate(tx, &t, false); err != nil {
					continue
				}
			}
			if !nodeAllows(n, tool, kind) || !available(req.Capabilities, tool) || !executionPreflightReady(n, tool, kind) || runBase == "" {
				continue
			}
			if priorFormal != nil {
				if !formalRetryMatches(t, p, *priorFormal, n, tool, kind, runBase, candidate, deliveryResume) {
					continue
				}
			}
			if kind == "implement" && t.ScopeContinuation != nil {
				if req.ScopeContinuationVersion != 1 {
					continue
				}
				if e = validateContinuationClaim(tx, t, p, n, runBase); e != nil {
					if problem, ok := e.(*domain.Error); ok {
						t.HoldReason = "human_decision"
						t.Version++
						if e = tx.Put("task", t.ID, t); e != nil {
							return nil, e
						}
						if e = s.audit(tx, a, "task.continuation_blocked", t.ID, problem.Message); e != nil {
							return nil, e
						}
						continue
					}
					return nil, e
				}
			}
			if kind == "implement" && t.GoalVersion != 0 && tool != "codex" &&
				req.ExecutionIntentVersion != domain.ExecutionIntentVersion {
				continue
			}
			model, effort, optionsValid := taskExecution(n, tool, settings)
			if !optionsValid {
				continue
			}
			ready, err := taskResourcesAvailable(tx, t)
			if err != nil {
				return nil, err
			}
			if !ready {
				continue
			}
			grant, progressManaged, e := executionGrant(tx, t, kind)
			if e != nil {
				return nil, e
			}
			if progressManaged && req.ProgressVersion != domain.ProgressVersion {
				continue
			}
			if !progressManaged && grant <= 0 {
				t.HoldReason = "budget"
				t.Version++
				if e = tx.Put("task", t.ID, t); e != nil {
					return nil, e
				}
				continue
			}
			// Reject unusable fixed inputs before acquiring resources, reserving
			// time or minting a Run. Other compatible work may still proceed.
			contextRun := domain.Run{Kind: kind, PolicyVersion: p.PolicyVersion,
				BaselineVersion: t.BaselineVersion, BaselineDigest: t.BaselineDigest,
				RequirementRevisions: copyRequirementBindings(t), GoalVersion: t.GoalVersion, GoalAuthorizationVersion: t.GoalAuthorizationVersion}
			if candidate != nil {
				contextRun.CandidateID = candidate.ID
				if candidate.ReviewRules != nil {
					contextRun.ReviewContractVersion = domain.ReviewContractVersion
					contextRun.ReviewRulesDigest = candidate.ReviewRules.Digest
				}
			}
			assignment, e := assignedTaskContext(tx, t, contextRun, p, candidate)
			if e != nil {
				var problem *domain.Error
				if !errors.As(e, &problem) {
					return nil, e
				}
				if err := s.blockTaskContext(tx, a, &t, e); err != nil {
					return nil, err
				}
				continue
			}
			for _, id := range t.HotResources {
				if e = tx.Put("resource", id, domain.Resource{ID: id, TaskID: t.ID}); e != nil {
					return nil, e
				}
			}
			now := s.Now()
			if kind == "implement" && taskDirected(t) && t.DevelopmentNodeID == "" {
				t.DevelopmentNodeID = n.ID
				if e = s.audit(tx, a, "task.development_pinned", t.ID, n.ID); e != nil {
					return nil, e
				}
			}
			if preclaimRecovered {
				if e = s.audit(tx, a, "task.preclaim_environment_recovered", t.ID, "原节点新鲜角色预检通过；无历史执行或候选，继续首次已批准任务"); e != nil {
					return nil, e
				}
			}
			t.Generation++
			r := domain.Run{BaselineVersion: t.BaselineVersion, BaselineDigest: t.BaselineDigest, ID: ID("run_"), Version: 1, TaskID: t.ID, NodeID: n.ID, Kind: kind, Tool: tool, State: "running", Generation: t.Generation, AuthorizationVersion: t.AuthorizationVersion, PolicyVersion: p.PolicyVersion, LeaseUntil: now.Add(s.Lease), Deadline: now.Add(time.Duration(grant) * time.Second), GrantSeconds: grant, Base: runBase, StartedAt: now}
			r.FixedHandoffDigest = fixedHandoffDigest
			if kind == "implement" && req.DeliveryOutcomeVersion == domain.DeliveryOutcomeContractVersion {
				r.DeliveryOutcomeVersion = req.DeliveryOutcomeVersion
				r.DeliveryMain = base
				if candidate != nil {
					r.DeliveryMain = candidate.Main
				}
				if deliveryResume {
					r.DeliveryMain = t.DeliveryOutcome.ResumeMain
				}
			}
			if deliveryResume {
				r.DeliveryBase = t.DeliveryOutcome.ResumeMain
				t.DeliveryOutcome.ResumeAuthorized = false
				t.DeliveryOutcome.ContinuationState = "claimed"
			}

			r.RequirementRevisions = copyRequirementBindings(t)
			r.Model, r.ReasoningEffort = model, effort
			if progressManaged {
				r.ProgressVersion = domain.ProgressVersion
				r.ProgressCheckSeconds = settings.ProgressCheckSeconds
				r.Deadline = time.Time{}
			}
			limitLease(&r)
			if candidate != nil {
				r.CandidateID = candidate.ID
				if candidate.ReviewRules != nil {
					r.ReviewContractVersion = domain.ReviewContractVersion
					r.ReviewRulesDigest = candidate.ReviewRules.Digest
				}
			}
			r.GoalVersion = t.GoalVersion
			r.GoalAuthorizationVersion = t.GoalAuthorizationVersion
			if e = reserveGoal(tx, t, grant); e != nil {
				return nil, e
			}
			t.ReservedSeconds += grant
			p.ReservedSeconds += grant
			t.CurrentRunID = r.ID
			t.Version++
			if kind == "implement" {
				t.State = "executing"
			}
			p.Version++
			if e = tx.Put("run", r.ID, r); e != nil {
				return nil, e
			}
			if e = tx.Put("task", t.ID, t); e != nil {
				return nil, e
			}
			if e = tx.Put("project", p.ID, p); e != nil {
				return nil, e
			}
			claimDetail := kind + ":" + tool
			if kind == "implement" && t.CodexPilotNodeID != "" {
				claimDetail += "; reason=owner_selected_runner"
			}
			if e = s.audit(tx, a, "run.claimed", r.ID, claimDetail); e != nil {
				return nil, e
			}
			assignment.Task, assignment.Run, assignment.Project = t, r, p
			if kind == "implement" {
				assignment.ScopeContinuation = t.ScopeContinuation
			}
			assignment.InputURL = "/api/v1/runs/" + r.ID + "/input.bundle"
			return assignment, nil
		}
		if reviewOnly {
			return nil, errNoFixedReview
		}
		return nil, nil
	})
}

func (s *Service) Heartbeat(ctx context.Context, a Actor, id string, req domain.HeartbeatRequest) (domain.HeartbeatResponse, error) {
	var out domain.HeartbeatResponse
	if a.Role != "node" {
		return out, domain.Fail("forbidden", "只有Runner可续约")
	}
	err := s.DB.Update(ctx, func(tx *store.Tx) error {
		var n domain.Node
		if e := tx.Get("node", a.NodeID, &n); e != nil {
			return e
		}
		if n.Revoked {
			return domain.Fail("forbidden", "节点已撤销")
		}
		var r domain.Run
		if e := tx.Get("run", id, &r); e != nil {
			return e
		}
		if r.NodeID != a.NodeID || r.Generation != req.Generation {
			return domain.Fail("stale_run", "执行归属不匹配")
		}
		var t domain.Task
		if e := tx.Get("task", r.TaskID, &t); e != nil {
			return e
		}
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		owns := t.CurrentRunID == id && t.Generation == r.Generation
		if owns && active(r) && s.Now().Before(r.LeaseUntil) {
			n.LastSeen = s.Now()
			if e = tx.Put("node", n.ID, n); e != nil {
				return e
			}
		}
		reason := ""
		if !active(r) || !s.Now().Before(r.LeaseUntil) || !owns {
			reason = "stale_run"
		} else if p.Paused || t.HoldReason != "" || t.State == "cancelled" || r.State == "cancel_requested" || t.CodexPilotNodeID != "" && !s.CodexPilotRouting {
			reason = "paused"
		} else if baselineRun(tx, r) != nil || t.AuthorizationVersion != r.AuthorizationVersion || p.PolicyVersion != r.PolicyVersion || failureTaskAuthority(tx, t) != nil {
			reason = "authorization_changed"
		}
		if active(r) && owns {
			before := r.ElapsedSeconds
			s.settle(&p, &t, &r, req.ElapsedSeconds, false)
			if e = settleRunGoal(tx, t, r, r.ElapsedSeconds-before, 0); e != nil {
				return e
			}
			if !domain.RunTimeValid(r, s.Now()) || !domain.ProgressManaged(r) && taskTimeSpent(tx, t) {
				reason = "budget"
			}
		}
		if reason != "" {
			out.Cancel = true
			out.Reason = reason
			if active(r) {
				r.State = "cancel_requested"
			}
		} else {
			if e = s.observeProgress(tx, &r, req.Progress); e != nil {
				return e
			}
			r.LeaseUntil = s.Now().Add(s.Lease)
			limitLease(&r)
		}
		// Terminal or displaced Runs are historical evidence. A late heartbeat
		// can request cancellation but cannot replace their recorded failure.
		if active(r) && owns {
			r.Detail = req.Detail
			if len(r.Detail) > 4096 {
				r.Detail = r.Detail[:4096]
			}
		}
		out.LeaseUntil = r.LeaseUntil
		if e = tx.Put("run", r.ID, r); e != nil {
			return e
		}
		if owns {
			if e = tx.Put("task", t.ID, t); e != nil {
				return e
			}
			if e = tx.Put("project", p.ID, p); e != nil {
				return e
			}
		}
		return nil
	})
	return out, err
}
func (s *Service) Complete(ctx context.Context, a Actor, key, id string, req domain.CompleteRequest) (json.RawMessage, error) {
	if a.Role != "node" {
		return nil, domain.Fail("forbidden", "只有Runner可交接")
	}
	if err := domain.ValidateReviewCommandObservations(req.ReviewCommandObservations); err != nil {
		return nil, err
	}
	if !validExecutionFailureCode(req.ExecutionFailureCode) || (req.ExecutionFailureCode != "" && req.Status != domain.CompletionTerminalFailure && req.Status != "failed" && req.Status != "transient_failure") {
		return nil, domain.Fail("invalid_input", "执行失败分类不合法")
	}
	if req.IntentStatus != "" && (req.Status != "stopped" || (req.IntentStatus != "scope_requested" && req.IntentStatus != "blocked")) {
		return nil, domain.Fail("invalid_input", "native intent disposition must be a scope/block stopped handoff")
	}
	return s.mutate(ctx, a, key, "run.complete."+id, req, func(tx *store.Tx) (any, error) {
		var n domain.Node
		if e := tx.Get("node", a.NodeID, &n); e != nil {
			return nil, e
		}
		if n.Revoked {
			return nil, domain.Fail("forbidden", "节点已撤销")
		}
		var r domain.Run
		if e := tx.Get("run", id, &r); e != nil {
			return nil, e
		}
		if r.NodeID != a.NodeID || r.Generation != req.Generation {
			return nil, domain.Fail("stale_run", "执行归属不匹配")
		}
		if windowsFormalFailureCode(req.ExecutionFailureCode) && (!requiresPreflight(n, r.Tool) || (r.Kind != "implement" && r.Kind != "review")) {
			return nil, domain.Fail("invalid_input", "正式执行失败只属于已授权的 Windows Codex 开发或审查运行")
		}
		var t domain.Task
		if e := tx.Get("task", r.TaskID, &t); e != nil {
			return nil, e
		}
		p, e := getProject(tx)
		if e != nil {
			return nil, e
		}
		if !active(r) && r.State != "lost" {
			return r, nil
		}
		owns := t.CurrentRunID == r.ID && t.Generation == r.Generation
		if len(req.ReviewCommandObservations) > 0 {
			if r.Kind != "review" {
				return nil, domain.Fail("invalid_input", "仅独立审查可附加沙箱命令观察")
			}
			if owns && r.AuthorizationVersion == t.AuthorizationVersion && r.PolicyVersion == p.PolicyVersion && req.Quiescent {
				r.ReviewCommandObservations = append([]domain.ReviewCommandObservation{}, req.ReviewCommandObservations...)
			}
		}
		if req.ScopePreservation != nil {
			if !req.Quiescent || r.Kind != "implement" {
				return nil, domain.Fail("invalid_result", "保全回执要求原实现进程确已停止")
			}
			if e = domain.ValidateScopePreservation(req.ScopePreservation, r); e != nil {
				return nil, e
			}
			r.ScopePreservation = req.ScopePreservation
			if owns {
				if e = saveScopeStopPreservation(tx, r); e != nil {
					return nil, e
				}
			}
		}
		if req.IntentStatus != "" && r.Kind != "implement" {
			return nil, domain.Fail("invalid_input", "native intent disposition requires an implementation Run")
		}
		if !owns {
			// Historical evidence can close its own execution, but never settle the
			// current task, create a candidate, or replace a newer execution's hold.
			r.Quiescent = r.Quiescent || req.Quiescent
			if r.Kind == "implement" {
				r.DeliveryOutcome = normalizeDeliveryReport(req.DeliveryOutcome, req.Quiescent)
			}
			r.Detail = req.Detail
			if r.DeliveryOutcomeVersion == domain.DeliveryOutcomeContractVersion {
				r.Detail = "历史交付状态已核对"
				if r.DeliveryOutcome != nil {
					r.Detail = r.DeliveryOutcome.Diagnosis
				}
			}
			r.SessionID = req.SessionID
			r.State = "lost"
			if r.Quiescent {
				r.State = "stopped"
				now := s.Now()
				r.FinishedAt = &now
			}
			r.Version++
			if e = tx.Put("run", r.ID, r); e != nil {
				return nil, e
			}
			return r, s.audit(tx, a, "run.completed", id, fmt.Sprintf("%s; accepted=false; historical=true", r.State))
		}
		valid := grantedGoalAuthority(tx, &t, r) && active(r) && r.State != "cancel_requested" && s.Now().Before(r.LeaseUntil) && runElapsedAllowed(r, req.ElapsedSeconds, s.Now()) && t.AuthorizationVersion == r.AuthorizationVersion && p.PolicyVersion == r.PolicyVersion && !p.Paused && t.HoldReason == "" && t.State != "cancelled"
		if t.CodexPilotNodeID != "" && !s.CodexPilotRouting {
			valid = false
		}
		if r.State != "lost" {
			elapsed := req.ElapsedSeconds
			if !s.Now().Before(r.LeaseUntil) || !req.Quiescent {
				// Unknown execution spends its whole finite grant, whether Expire
				// or a delayed completion observes the timeout first.
				elapsed = r.GrantSeconds
			}
			before := r.ElapsedSeconds
			s.settle(&p, &t, &r, elapsed, true)
			if e = settleRunGoal(tx, t, r, r.ElapsedSeconds-before, runRemainingReservation(r)); e != nil {
				return nil, e
			}
		}
		r.Quiescent = req.Quiescent
		r.Detail = req.Detail
		if !windowsFormalFailureCode(r.FailureKind) || req.ExecutionFailureCode != "" {
			r.FailureKind = req.ExecutionFailureCode
		}
		if e = invalidateLaunchPreflight(tx, n, r, req.ExecutionFailureCode); e != nil {
			return nil, e
		}
		r.SessionID = req.SessionID
		now := s.Now()
		r.FinishedAt = &now
		r.State = "stopped"
		if !req.Quiescent {
			if t.HoldReason == "" {
				t.HoldReason = "offline"
			}
			r.State = "lost"
			valid = false
		}
		if !domain.ProgressManaged(r) && taskTimeSpent(tx, t) {
			if t.HoldReason == "" || t.HoldReason == "offline" {
				t.HoldReason = "budget"
			}
			valid = false
		}
		if req.Status == "stopped" {
			valid = false
		}
		deliveryHeld, err := recordDeliveryOutcome(tx, &t, &r, req, valid)
		if err != nil {
			return nil, err
		}
		if r.DeliveryOutcomeVersion == domain.DeliveryOutcomeContractVersion {
			r.Detail = "交付结果待核验"
			if r.DeliveryOutcome != nil {
				r.Detail = r.DeliveryOutcome.Diagnosis
			}
		}

		if deliveryHeld {
			if r.Quiescent {
				if req.Status == "succeeded" {
					r.State = "succeeded"
				} else if req.Status != "stopped" {
					r.State = "failed"
				}
			}
		} else if valid && req.Status == "succeeded" {
			if r.Kind == "implement" {
				if req.Head == "" || req.ArtifactID == "" {
					return nil, domain.Fail("invalid_input", "实现结果需要固定提交和代码材料")
				}
				var ar domain.Artifact
				if e = tx.Get("artifact", req.ArtifactID, &ar); e != nil || ar.RunID != r.ID {
					return nil, domain.Fail("invalid_input", "代码材料不属于本Run")
				}
				if t.CurrentCandidateID != "" {
					var old domain.Candidate
					if e = tx.Get("candidate", t.CurrentCandidateID, &old); e != nil {
						return nil, e
					}
					if old.State == "landing" || old.State == "reconciling" {
						return nil, domain.Fail("conflict", "旧候选正在对账")
					}
					if e = preserveInvalidatedDeliveryWitness(tx, old); e != nil {
						return nil, e
					}
					old.State = "invalidated"
					old.Version++
					if e = tx.Put("candidate", old.ID, old); e != nil {
						return nil, e
					}
				}
				base := r.Base
				if r.DeliveryBase != "" {
					base = r.DeliveryBase
				}
				if r.CandidateID != "" {
					var prior domain.Candidate
					if e = tx.Get("candidate", r.CandidateID, &prior); e != nil {
						return nil, e
					}
					// Repairs of a verified C retain the cumulative task diff M..H.
					if prior.Commit == r.Base && prior.Main != "" {
						base = prior.Main
					}
				}
				c := domain.Candidate{BaselineVersion: r.BaselineVersion, BaselineDigest: r.BaselineDigest, ID: ID("cand_"), Version: 1, TaskID: t.ID, SourceRunID: r.ID, AuthorizationVersion: t.AuthorizationVersion, PolicyVersion: p.PolicyVersion, Base: base, Head: req.Head, State: "accepted", CreatedAt: now}
				if e = tx.Put("candidate", c.ID, c); e != nil {
					return nil, e
				}
				if e = tx.Put("candidate_artifact", c.ID, ar); e != nil {
					return nil, e
				}
				t.CurrentCandidateID = c.ID
				t.ScopeContinuation = nil
				t.State = "awaiting_integration"
				r.Head = req.Head
			} else if r.Kind == "review" {
				var c domain.Candidate
				if e = tx.Get("candidate", r.CandidateID, &c); e != nil {
					return nil, e
				}
				if c.ID != t.CurrentCandidateID || c.Commit != r.Base || req.Review == nil || req.Review.Candidate != c.Commit {
					return nil, domain.Fail("invalid_input", "评审对象不匹配")
				}
				if e = applyCandidateReview(tx, s, &t, r, &c, *req.Review); e != nil {
					return nil, e
				}
				if e = tx.Put("candidate", c.ID, c); e != nil {
					return nil, e
				}
			}
			r.State = "succeeded"
		} else if valid && req.Status != "stopped" {
			r.State = "failed"
			if t.ScopeContinuation != nil || req.ExecutionFailureCode != "" && req.ExecutionFailureCode != "execution_failed" {
				t.HoldReason = "human_decision"
			} else if req.Status == "transient_failure" && t.Retries < t.MaxRetries {
				t.Retries++
				if r.Kind == "implement" {
					t.State = "ready"
				}
			} else if req.Status == "failed" && r.Kind == "implement" && t.Repairs < t.MaxRepairs {
				t.Repairs++
				t.State = "ready"
			} else {
				t.HoldReason = "human_decision"
			}
		} else if t.State != "cancelled" && t.HoldReason == "" {
			t.HoldReason = "offline"
		}
		if deliveryHeld {
			if r.Quiescent {
				t.CurrentRunID = ""
			}
		} else if !valid || req.Status == "stopped" {
			// An explicit native disposition needs Owner attention even if
			// authority expired or a stop receipt is missing. Preserve stronger
			// holds and require independent evidence of process shutdown.
			noReplay := t.ScopeContinuation != nil || req.IntentStatus != "" || req.Status == domain.CompletionTerminalFailure || req.ExecutionFailureCode != "" && req.ExecutionFailureCode != "execution_failed"
			if noReplay && t.State != "cancelled" && (t.HoldReason == "" || t.HoldReason == "offline") {
				t.HoldReason = "human_decision"
			}
			if _, e = s.recoverStopped(tx, p, &t, r); e != nil {
				return nil, e
			}
		} else {
			t.CurrentRunID = ""
		}
		t.Version++
		r.Version++
		if e = tx.Put("run", id, r); e != nil {
			return nil, e
		}
		if r.Kind == "review" && r.State == "succeeded" && t.CurrentCandidateID != "" {
			var c domain.Candidate
			if e = tx.Get("candidate", t.CurrentCandidateID, &c); e != nil {
				return nil, e
			}
			if c.State == "ready_to_land" || c.State == "review_only" {
				if e = refreshDeliveryVerification(tx, p, &t, c); e != nil {
					return nil, e
				}
			}
		}
		if t.State == "cancelled" && r.Quiescent {
			if e = releaseResources(tx, t.ID); e != nil {
				return nil, e
			}
		}
		if e = tx.Put("task", t.ID, t); e != nil {
			return nil, e
		}
		if e = tx.Put("project", p.ID, p); e != nil {
			return nil, e
		}
		if e = s.taskDecision(tx, t, r.Detail); e != nil {
			return nil, e
		}
		if r.DeliveryOutcomeVersion == domain.DeliveryOutcomeContractVersion && t.DeliveryOutcome != nil && t.DeliveryOutcome.SourceRunID == r.ID {
			return r, s.audit(tx, a, "run.completed", id, fmt.Sprintf("process=%s; artifact_receipt=%s; business=%s", r.State, t.DeliveryOutcome.ArtifactState, t.DeliveryOutcome.Outcome))
		}
		return r, s.audit(tx, a, "run.completed", id, fmt.Sprintf("%s; accepted=%t", r.State, valid))
	})
}
func queueRepair(t *domain.Task, c *domain.Candidate, repairable bool) {
	if t.State == "cancelled" || t.State == "integrated" || t.HoldReason != "" {
		return
	}
	if repairable && t.Repairs < t.MaxRepairs {
		t.Repairs++
		t.State = "ready"
		t.CurrentCandidateID = ""
		t.HoldReason = ""
	} else {
		t.HoldReason = "human_decision"
	}
	t.CurrentRunID = ""
}
func (s *Service) Expire(ctx context.Context) error {
	return s.DB.Update(ctx, func(tx *store.Tx) error {
		if err := s.expireDSHPreparations(tx); err != nil {
			return err
		}
		p, e := getProject(tx)
		if errors.Is(e, domain.ErrNotFound) {
			return nil
		}
		if e != nil {
			return e
		}
		runs, e := store.List[domain.Run](tx, "run")
		if e != nil {
			return e
		}
		for _, r := range runs {
			if !active(r) || s.Now().Before(r.LeaseUntil) {
				continue
			}
			var t domain.Task
			if e = tx.Get("task", r.TaskID, &t); e != nil {
				return e
			}
			owns := t.CurrentRunID == r.ID && t.Generation == r.Generation
			// Unknown execution conservatively spends its entire finite grant. A later
			// observation can confirm quiescence, but never silently refunds uncertainty.
			// Historical executions are already fenced and cannot debit a new Run.
			if owns {
				before := r.ElapsedSeconds
				s.settle(&p, &t, &r, r.GrantSeconds, true)
				if e = settleRunGoal(tx, t, r, r.ElapsedSeconds-before, 0); e != nil {
					return e
				}
			}
			r.State = "lost"
			r.Version++
			r.Detail = "租约已失效，等待进程停止确认"
			if owns && t.HoldReason == "" {
				t.HoldReason = "offline"
			}
			if e = tx.Put("run", r.ID, r); e != nil {
				return e
			}
			if owns {
				if e = tx.Put("task", t.ID, t); e != nil {
					return e
				}
			}
			if e = s.audit(tx, Actor{ID: "center"}, "run.expired", r.ID, ""); e != nil {
				return e
			}
		}
		// Stop confirmation may arrive while the project is paused. Keep the old
		// ownership as a durable recovery marker and advance it after resume.
		for _, r := range runs {
			if !r.Quiescent || active(r) {
				continue
			}
			var t domain.Task
			if e = tx.Get("task", r.TaskID, &t); e != nil {
				return e
			}
			changed, err := s.recoverStopped(tx, p, &t, r)
			if err != nil {
				return err
			}
			if changed {
				t.Version++
				if e = tx.Put("task", t.ID, t); e != nil {
					return e
				}
			}
		}
		tasks, e := store.List[domain.Task](tx, "task")
		if e != nil {
			return e
		}
		for _, task := range tasks {
			if e = s.taskDecision(tx, task, ""); e != nil {
				return e
			}
		}
		if e = s.goalBudgetDecision(tx); e != nil {
			return e
		}
		return tx.Put("project", p.ID, p)
	})
}
func (s *Service) AssignmentRun(ctx context.Context, a Actor, id string) (domain.Run, error) {
	var r domain.Run
	e := s.DB.View(ctx, func(tx *store.Tx) error {
		if e := tx.Get("run", id, &r); e != nil {
			return e
		}
		if _, e := nodeConsoleActor(tx, a); e != nil {
			return e
		}
		if a.Role != "node" || r.NodeID != a.NodeID {
			return domain.Fail("forbidden", "无权读取此Run")
		}
		return nil
	})
	return r, e
}

// RunContext exposes only an execution's task context to its owning node.
func (s *Service) RunContext(ctx context.Context, a Actor, id string) (domain.Assignment, error) {
	var out domain.Assignment
	e := s.DB.View(ctx, func(tx *store.Tx) error {
		// Authentication and material read share one snapshot; revocation
		// cannot race a second transaction that reads newly broadened facts.
		if _, e := nodeConsoleActor(tx, a); e != nil {
			return e
		}
		if e := tx.Get("run", id, &out.Run); e != nil {
			return e
		}
		r := out.Run
		if a.Role != "node" || r.NodeID != a.NodeID {
			return domain.Fail("forbidden", "无权读取此Run")
		}
		if e := tx.Get("task", r.TaskID, &out.Task); e != nil {
			return e
		}
		var e error
		if e = baselineRun(tx, r); e != nil {
			return e
		}
		if e = requirementTaskGate(tx, out.Task); e != nil {
			return e
		}
		out.Requirements, e = assignedRequirements(tx, out.Task, r)
		if e != nil {
			return e
		}
		v, e := initialization(tx)
		if e != nil {
			return e
		}
		out.Baseline = v.ApprovedBaseline
		out.GoalContext, e = assignedRunGoal(tx, r)
		if e != nil {
			return e
		}
		out.Project, e = getProject(tx)
		if e != nil {
			return e
		}
		if r.CandidateID != "" {
			var c domain.Candidate
			if e = tx.Get("candidate", r.CandidateID, &c); e != nil {
				return e
			}
			out.Candidate = &c
		}
		out.FailureRecoveryVersion = 1
		if out.Task.GoalVersion == 0 {
			out.FailureRecoveryVersion = 0
		}
		out.FailureContext, e = assignmentFailureContext(tx, out.Task)
		if e != nil {
			return e
		}
		// Historical contexts may be read, but only the live, current grant
		// may retrieve review evidence after reconnect.
		if r.Kind == "review" && r.State == "running" && out.Task.CurrentRunID == r.ID &&
			out.Task.Generation == r.Generation && r.AuthorizationVersion == out.Task.AuthorizationVersion &&
			r.PolicyVersion == out.Project.PolicyVersion && !out.Project.Paused && out.Task.HoldReason == "" &&
			s.Now().Before(r.LeaseUntil) && s.Now().Before(r.Deadline) && out.Task.State == "awaiting_integration" && out.Task.ApprovedVersion > 0 &&
			out.Candidate != nil && out.Candidate.Commit == r.Base && out.Candidate.State == "reviewing" && out.Candidate.Review == nil &&
			candidateAuthority(tx, out.Task, out.Project, *out.Candidate) {
			if e = attachFixedReviewEvidence(tx, &out); e != nil {
				return e
			}
		} else if r.Kind == "review" && out.Candidate != nil {
			sanitizeReviewAssignment(&out)
		}
		return domain.ValidateAssignmentContext(out)
	})
	return out, e
}
