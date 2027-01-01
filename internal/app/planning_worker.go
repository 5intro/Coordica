package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"coordica/internal/domain"
	"coordica/internal/localfile"
	"coordica/internal/store"
)

// PlanningExecutor is owned by the planning worker. Deterministic test
// executors use the same fencing and accounting, without native tool claims.
type PlanningExecutor interface {
	Execute(context.Context, string, string, func(int) error) (PlanningOutcome, error)
}

// Native executors accept the immutable choice carried by each operation.
// Legacy deterministic fixtures only implement the original default executor.
type SelectedPlanningExecutor interface {
	ExecuteSelected(context.Context, domain.LeaderSelection, string, string, func(int) error) (PlanningOutcome, error)
}
type PlanningOutcome struct {
	DocumentGrant        string    `json:"document_grant,omitempty"`
	FailureAssessmentID  string    `json:"failure_assessment_id,omitempty"`
	RequirementChangeID  string    `json:"requirement_change_id,omitempty"`
	RunID                string    `json:"run_id"`
	Purpose              string    `json:"purpose"`
	AccountingTarget     string    `json:"accounting_target"`
	ConversationID       string    `json:"conversation_id"`
	AuthorizationVersion int64     `json:"authorization_version"`
	FinishedAt           time.Time `json:"finished_at"`
	Generation           int64     `json:"generation"`
	DocumentVersion      int64     `json:"document_version"`
	Output               string    `json:"output"`
	SessionID            string    `json:"session_id"`
	TreeStopped          bool      `json:"tree_stopped"`
	ElapsedSeconds       int64     `json:"elapsed_seconds"`
	Error                string    `json:"error"`
	FailureCode          string    `json:"failure_code,omitempty"`
}
type PlanningWorker struct {
	Service          *Service
	Executor         PlanningExecutor
	ExecutionAdapter string
}

func (w *PlanningWorker) receipt(id string) string {
	return filepath.Join(w.Service.Dir, "planning-outcomes", id+".json")
}
func (w *PlanningWorker) reserve(ctx context.Context) (domain.PlanningRun, domain.PlanningDocument, []domain.LeaderMessage, error) {
	s := w.Service
	var run domain.PlanningRun
	var d domain.PlanningDocument
	var messages []domain.LeaderMessage
	e := s.DB.Update(ctx, func(tx *store.Tx) error {
		busy, e := initializationBusy(tx)
		if e != nil {
			return e
		}
		if busy {
			return nil
		}
		runs, e := store.List[domain.PlanningRun](tx, "planning_run")
		if e != nil {
			return e
		}
		for _, r := range runs {
			if r.State == "running" || r.State == "unknown_live" || r.State == "pending_result" || r.State == "cancel_requested" && !r.Settled && r.GrantSeconds > 0 {
				return nil
			}
		}
		for _, r := range runs {
			if r.State != "queued" {
				continue
			}
			if r.Purpose == domain.ConsultationPurpose {
				d, e = goalDocument(tx)
			} else {
				e = tx.Get("planning_document", "current", &d)
			}
			if e != nil {
				return e
			}
			p, e := getProject(tx)
			if e != nil {
				return e
			}
			settings, e := automation(tx)
			if e != nil {
				return e
			}
			if r.Purpose == continuousPlanningPurpose {
				if _, err := continuousPlanningRunAuthority(tx, s, r, true); err != nil {
					if !isContinuousDomainError(err) && !errors.Is(err, domain.ErrNotFound) {
						return err
					}
					settleQueuedWithoutLaunch(&r)
					r.State, r.Detail, r.Version = "stale", err.Error(), r.Version+1
					return tx.Put("planning_run", r.ID, r)
				}
			}
			if r.Purpose == domain.ConsultationPurpose {
				if e = w.reserveConsultation(tx, &r, d, &p, settings); e != nil {
					return e
				}
				if r.State == "running" {
					run = r
				}
				return nil
			}
			if r.Purpose == domain.DocumentProposalPurpose || r.DocumentBinding != nil {
				if err := documentAuthority(tx, r); err != nil {
					settleQueuedWithoutLaunch(&r)
					r.State, r.Detail, r.Version = "stale", errDocumentChanged.Error(), r.Version+1
					return tx.Put("planning_run", r.ID, r)
				}
			} else if e = bindPlanningRequirements(tx, d, &r); e != nil {
				return e
			}
			if d.Version != r.DocumentVersion || d.AuthorizationVersion != r.AuthorizationVersion ||
				(r.ScopeRequestID != "" || r.RequirementChangeID != "" || r.FailureAssessmentID != "") &&
					(!settings.Enabled || settings.Version != r.AutomationVersion) ||
				!requirementPlanCurrent(tx, r) || !failurePlanningCurrent(tx, r) {
				settleQueuedWithoutLaunch(&r)
				r.State = "stale"
				r.Version++
				if e = s.blockPlanningAssessment(tx, r, d, "goal, requirement or automation policy changed before assessment"); e != nil {
					return e
				}
				return tx.Put("planning_run", r.ID, r)
			}
			baseline, e := initialization(tx)
			if e != nil {
				return e
			}
			if p.Paused || baselineGate(tx, nil, false) != nil || r.BaselineVersion != baseline.ApprovedVersion || r.BaselineDigest != baseline.ApprovedDigest {
				return nil
			}
			validDraftTargets, err := pinDraftApprovalTargets(tx, &r, d, settings)
			if err != nil {
				return err
			}
			if !validDraftTargets {
				settleQueuedWithoutLaunch(&r)
				r.State, r.Detail, r.Version = "stale", "选中的草稿或自动审批策略已更新；未启动 Leader", r.Version+1
				return tx.Put("planning_run", r.ID, r)
			}
			grant := planningGrant(settings, d)
			if grant <= 0 {
				settleQueuedWithoutLaunch(&r)
				r.State = "blocked"
				r.Detail = "planning or goal budget exhausted"
				r.Version++
				if e = tx.Put("planning_run", r.ID, r); e != nil {
					return e
				}
				if e = s.blockPlanningAssessment(tx, r, d, r.Detail); e != nil {
					return e
				}
				return s.decision(tx, "planning_run", r.ID, r.Version, d, "budget", r.Detail, []string{"dismiss", "edit_budget"})
			}
			r.State = "running"
			r.ApprovalPolicyDigest = taskApprovalPolicyDigest(p)
			r.ExecutionAdapter = "injected"
			if w.ExecutionAdapter != "" {
				r.ExecutionAdapter = w.ExecutionAdapter
			}
			if r.Leader != nil {
				r.ExecutionAdapter = r.Leader.Tool
			}
			r.Version++
			r.StartedAt = s.Now()
			r.GrantSeconds = grant
			r.Deadline = r.StartedAt.Add(time.Duration(grant) * time.Second)
			r.LeaseUntil = r.StartedAt.Add(s.Lease)
			if r.Deadline.Before(r.LeaseUntil) {
				r.LeaseUntil = r.Deadline
			}
			d.ReservedSeconds += grant
			d.PlanningReservedSeconds += grant
			p.ReservedSeconds += grant
			p.Version++
			if e = tx.Put("planning_document", "current", d); e != nil {
				return e
			}
			if e = tx.Put("project", p.ID, p); e != nil {
				return e
			}
			if e = tx.Put("planning_run", r.ID, r); e != nil {
				return e
			}
			if e = s.audit(tx, Actor{ID: "center"}, "planning.started", r.ID, ""); e != nil {
				return e
			}
			if r.Purpose != domain.DocumentProposalPurpose {
				messages, e = store.List[domain.LeaderMessage](tx, "leader_message")
			}
			run = r
			return e
		}
		return nil
	})
	return run, d, messages, e
}

func bindPlanningRequirements(tx *store.Tx, d domain.PlanningDocument, r *domain.PlanningRun) error {
	requirements, e := authorizedGoalRequirements(tx, d)
	if e != nil {
		return e
	}
	ids := make([]string, 0, len(requirements)+1)
	for _, requirement := range requirements {
		ids = append(ids, requirement.ID)
	}
	if r.RequirementChangeID != "" {
		var change domain.RequirementChange
		if e = tx.Get("requirement_change", r.RequirementChangeID, &change); e != nil {
			return e
		}
		ids = append(ids, change.RequirementID)
	}
	r.RequirementRevisions, e = requirementPlanBindings(tx, ids)
	return e
}

func (w *PlanningWorker) Tick(ctx context.Context) error {
	if e := w.reconcile(ctx, false); e != nil {
		return e
	}
	if e := w.queueScopes(ctx); e != nil {
		return e
	}
	if e := w.queueRequirementChanges(ctx); e != nil {
		return e
	}
	if e := (FailureRecoveries{Service: w.Service}).queue(ctx); e != nil {
		return e
	}
	if w.Executor == nil {
		return errors.New("planning executor required")
	}
	if e := w.queueContinuousPlanning(ctx); e != nil {
		return e
	}
	r, d, messages, e := w.reserve(ctx)
	if e != nil || r.ID == "" {
		return e
	}
	// Keep the read-only working directory away from center credentials and
	// publication state. Only document/chat context is supplied to the adapter.
	dir, e := os.MkdirTemp("", "coordica-planning-"+r.ID+"-"+fmt.Sprint(r.Generation)+"-")
	if e != nil {
		return w.record(ctx, r, PlanningOutcome{Generation: r.Generation, DocumentVersion: r.DocumentVersion, TreeStopped: true, Error: e.Error()})
	}
	if e = w.Service.DB.Update(ctx, func(tx *store.Tx) error {
		var current domain.PlanningRun
		if e := tx.Get("planning_run", r.ID, &current); e != nil {
			return e
		}
		if current.State != "running" || current.Generation != r.Generation || !failurePlanningCurrent(tx, current) || !continuousPlanningCurrent(tx, w.Service, current) || current.Purpose == domain.ConsultationPurpose && !consultationCurrent(tx, current) {
			return domain.Fail("stale_run", "planning canceled before launch")
		}
		current.WorkingDirectory = dir
		return tx.Put("planning_run", r.ID, current)
	}); e != nil {
		os.RemoveAll(dir)
		return w.record(context.WithoutCancel(ctx), r, PlanningOutcome{Generation: r.Generation, DocumentVersion: r.DocumentVersion, TreeStopped: true, Error: e.Error()})
	}
	var prompt string
	switch {
	case r.Purpose == domain.DocumentProposalPurpose:
		prompt, e = w.documentPrompt(ctx, r)
	case r.RequirementChangeID != "":
		prompt, e = w.requirementPrompt(ctx, r, dir)
	case r.Purpose == domain.FailureRecoveryPurpose:
		prompt, e = (FailureRecoveries{Service: w.Service}).prompt(ctx, r, dir)
	case r.Purpose == domain.ConsultationPurpose:
		prompt, e = w.consultationPrompt(ctx, r)
	default:
		prompt, e = w.planningPrompt(ctx, r, d, messages, dir)
	}
	if e != nil {
		os.RemoveAll(dir)
		return w.record(context.WithoutCancel(ctx), r, PlanningOutcome{Generation: r.Generation, DocumentVersion: r.DocumentVersion, TreeStopped: true, Error: e.Error()})
	}
	execCtx, finish := startPlanningWatch(ctx, w, r)
	defer finish()
	outcome, err := executePlanningLeader(execCtx, w, r, dir, prompt)
	if outcome.TreeStopped {
		defer os.RemoveAll(dir)
	}
	outcome.FinishedAt = w.Service.Now()
	outcome.Generation = r.Generation
	outcome.DocumentVersion = r.DocumentVersion
	bindPlanningOutcome(&outcome, r)
	if err != nil {
		outcome.Error = errDetail(err)
	}
	// Persist evidence before database completion. Recovery never relies on PID
	// disappearance or a model's assertion that execution has stopped.
	data, e := json.Marshal(outcome)
	if e == nil {
		e = os.MkdirAll(filepath.Dir(w.receipt(r.ID)), 0700)
	}
	if e == nil {
		e = localfile.WritePrivate(w.receipt(r.ID), data)
	}
	if e != nil {
		outcome.Error = "durable receipt failed: " + e.Error()
		if settleErr := w.record(context.WithoutCancel(ctx), r, outcome); settleErr != nil {
			return errors.Join(e, settleErr)
		}
		return e
	}
	return w.record(context.WithoutCancel(ctx), r, outcome)
}

// Close only the open stop decision fenced to this exact pre-stop source
// version. Its evidence and identity remain historical; no authority is granted.
func (s *Service) reconcilePlanningStopDecisions(tx *store.Tx, r domain.PlanningRun) error {
	all, e := store.List[domain.Decision](tx, "decision")
	if e != nil {
		return e
	}
	for _, d := range all {
		if d.Status != "open" || d.Kind != "unknown_live" || d.SourceKind != "planning_run" || d.SourceID != r.ID || d.SourceVersion != r.Version {
			continue
		}
		d.Status = "resolved"
		d.Resolution = "reconciled: authenticated same-Run process tree stop receipt"
		d.Version++
		if e = tx.Put("decision", d.ID, d); e != nil {
			return e
		}
		if e = s.audit(tx, Actor{ID: "center"}, "decision.stop_reconciled", d.ID, d.Resolution); e != nil {
			return e
		}
	}
	return nil
}
func (w *PlanningWorker) reconcile(ctx context.Context, restart bool) error {
	var runs []domain.PlanningRun
	if e := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		var e error
		runs, e = store.List[domain.PlanningRun](tx, "planning_run")
		return e
	}); e != nil {
		return e
	}
	for _, r := range runs {
		// Recover only the exact historical continuous pre-reservation shape.
		// All other stale/uncertain histories remain fenced.
		if restart && legacyUnsettledContinuousRejection(r) {
			if e := w.recoverUnstartedContinuousRejection(ctx, r); e != nil {
				return e
			}
		}
		if r.TreeStopped && r.WorkingDirectory != "" {
			if e := w.Service.cleanupPlanningDirectory(ctx, r.ID); e != nil {
				return e
			}
		}
		if r.State == "pending_result" {
			if e := w.apply(ctx, r.ID); e != nil {
				return e
			}
			continue
		}
		if r.State != "running" && r.State != "cancel_requested" && r.State != "unknown_live" {
			continue
		}
		if r.GrantSeconds == 0 {
			if e := w.Service.DB.Update(ctx, func(tx *store.Tx) error {
				var current domain.PlanningRun
				if e := tx.Get("planning_run", r.ID, &current); e != nil {
					return e
				}
				if current.Generation != r.Generation || current.GrantSeconds != 0 || current.State != "cancel_requested" {
					return nil
				}
				r = current
				r.State = "stopped"
				r.TreeStopped = true
				r.Settled = true
				r.Version++
				if e := tx.Put("planning_run", r.ID, r); e != nil {
					return e
				}
				return syncConversation(tx, r)
			}); e != nil {
				return e
			}
			continue
		}
		out := PlanningOutcome{Generation: r.Generation, DocumentVersion: r.DocumentVersion, Error: "center restart: no durable process-tree stop evidence"}
		data, e := os.ReadFile(w.receipt(r.ID))
		if e == nil {
			if e = json.Unmarshal(data, &out); e != nil || !planningReceiptMatches(r, out) {
				// Mismatched/untrusted evidence cannot clear a stop barrier.
				if r.State == "unknown_live" {
					continue
				}
				out = PlanningOutcome{Generation: r.Generation, DocumentVersion: r.DocumentVersion, Error: "invalid durable receipt"}
			}
			if r.State == "unknown_live" && !out.TreeStopped {
				continue
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		} else if r.State == "unknown_live" || !restart && w.Service.Now().Before(r.LeaseUntil) {
			continue
		}
		if e = w.record(ctx, r, out); e != nil {
			return e
		}
	}
	return nil
}

func bindPlanningOutcome(out *PlanningOutcome, r domain.PlanningRun) {
	out.DocumentGrant = documentGrant(r)
	out.FailureAssessmentID = r.FailureAssessmentID
	out.RequirementChangeID = r.RequirementChangeID
	out.RunID = r.ID
	out.Purpose = r.Purpose
	out.AccountingTarget = r.AccountingTarget
	out.ConversationID = r.ConversationID
	out.AuthorizationVersion = r.AuthorizationVersion
}
func planningReceiptMatches(r domain.PlanningRun, out PlanningOutcome) bool {
	return out.DocumentGrant == documentGrant(r) && out.RunID == r.ID && out.Purpose == r.Purpose &&
		out.FailureAssessmentID == r.FailureAssessmentID && out.RequirementChangeID == r.RequirementChangeID &&
		out.AccountingTarget == r.AccountingTarget && out.ConversationID == r.ConversationID &&
		out.AuthorizationVersion == r.AuthorizationVersion && out.Generation == r.Generation && out.DocumentVersion == r.DocumentVersion
}

func (s *Service) blockPlanningAssessment(tx *store.Tx, r domain.PlanningRun, d domain.PlanningDocument, detail string) error {
	if err := blockFailureAssessment(tx, s, r, detail); err != nil {
		return err
	}
	if e := blockRequirementAssessment(tx, r, detail); e != nil {
		return e
	}
	return s.blockScopeAssessment(tx, r, d, detail)
}
