package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"encoding/json"
	"fmt"
	"strings"
)

// recoverStopped advances only the execution that still owns the task. The
// caller persists the changed task and its version in the same transaction as
// the stop evidence. Network delivery and selecting a new Runner remain Claim's
// responsibility; a stopped execution never regains its old lease.
func (s *Service) recoverStopped(tx *store.Tx, p domain.Project, t *domain.Task, r domain.Run) (bool, error) {
	if t.CurrentRunID != r.ID || t.Generation != r.Generation || !r.Quiescent || (r.State != "stopped" && r.State != "lost") {
		return false, nil
	}
	if deliveryHolding(*t) {
		t.CurrentRunID = ""
		if t.DeliveryOutcome.ContinuationState == "claimed" {
			t.DeliveryOutcome.ContinuationState = "waiting_stop_evidence"
			t.DeliveryOutcome.Holding = true
			t.DeliveryOutcome.ResumeAuthorized = false
			// Keep prior Head as historical provenance, but explicitly block its reuse.
			t.DeliveryOutcome.Reason = "续作停止但未交回新材料；保留上一快照，先核对原执行以免丢失新改动"
			t.HoldReason = "delivery_verification"
		}
		return true, nil
	}
	if domain.TaskFinished(*t) || t.ApprovedVersion == 0 || (t.HoldReason != "" && t.HoldReason != "offline") {
		t.CurrentRunID = ""
		return true, nil
	}
	block := func(reason, detail string) (bool, error) {
		t.CurrentRunID = ""
		t.HoldReason = reason
		return true, s.audit(tx, Actor{ID: "center"}, "task.recovery_blocked", t.ID, detail)
	}
	if t.AuthorizationVersion != r.AuthorizationVersion || p.PolicyVersion != r.PolicyVersion {
		return block("human_decision", "旧执行授权或项目策略已变化，不能自动恢复")
	}
	// Match Complete's no-replay rule. Stop evidence for a lost continuation
	// does not authorize restoring the previous workspace a second time.
	if r.Kind == "implement" && t.ScopeContinuation != nil {
		return block("human_decision", "续作执行已停止，请核对保全记录后明确恢复")
	}
	// A different unknown process is also a fence. This matters after a restored
	// backup or when a historical stop confirmation arrives out of order.
	runs, e := store.List[domain.Run](tx, "run")
	if e != nil {
		return false, e
	}
	for _, old := range runs {
		if old.ID != r.ID && old.TaskID == t.ID && !old.Quiescent && (active(old) || old.State == "lost") {
			changed := t.HoldReason != "offline"
			t.HoldReason = "offline"
			return changed, nil
		}
	}
	if p.Paused {
		changed := t.HoldReason != "offline"
		t.HoldReason = "offline"
		return changed, nil
	}
	if taskTimeExhausted(tx, *t) {
		return block("budget", "停止已确认，但累计剩余预算不足")
	}
	if r.Kind == "implement" && t.CurrentCandidateID != "" {
		var c domain.Candidate
		if e = tx.Get("candidate", t.CurrentCandidateID, &c); e != nil {
			return false, e
		}
		if t.State != "awaiting_integration" || c.AuthorizationVersion != t.AuthorizationVersion || c.PolicyVersion != p.PolicyVersion || (c.State != "accepted" && c.State != "prechecking" && c.State != "reviewing" && c.State != "validating" && c.State != "ready_to_land") {
			return block("human_decision", "已受理候选状态不允许自动恢复")
		}
		// Already accepted material proceeds through its existing gates; the old
		// implementation is never dispatched again merely because delivery failed.
		t.CurrentRunID = ""
		t.HoldReason = ""
		return true, s.audit(tx, Actor{ID: "center"}, "task.automatically_recovered", t.ID, "保留已受理候选，继续集成流程")
	}
	switch r.Kind {
	case "implement":
		if t.State != "executing" {
			return block("human_decision", "任务状态不允许重新开发")
		}
	case "verification":
		if t.Verification == nil || t.State != "executing" || t.Verification.Commit != r.Base {
			return block("human_decision", "verification snapshot changed")
		}
	case "review", "validation":
		var c domain.Candidate
		if t.State != "awaiting_integration" || t.CurrentCandidateID != r.CandidateID || r.CandidateID == "" {
			return block("human_decision", "恢复对象已不再是当前候选")
		}
		if e = tx.Get("candidate", r.CandidateID, &c); e != nil {
			return false, e
		}
		if c.Commit != r.Base || c.AuthorizationVersion != t.AuthorizationVersion || c.PolicyVersion != p.PolicyVersion {
			return block("human_decision", "固定候选或其授权已变化")
		}
		if r.Kind == "review" && (c.State != "reviewing" || c.Review != nil) || r.Kind == "validation" && c.State != "prechecking" && (c.State != "validating" || c.Review == nil || c.Review.Verdict != "approve" || c.Review.Candidate != c.Commit) {
			return block("human_decision", "固定候选不允许重试当前步骤")
		}
	default:
		return block("human_decision", "未知执行类型不能自动恢复")
	}
	if t.Retries >= t.MaxRetries {
		return block("human_decision", "自动恢复重试次数已用尽")
	}
	t.Retries++
	t.CurrentRunID = ""
	t.HoldReason = ""
	if r.Kind == "implement" || r.Kind == "verification" {
		t.State = "ready"
	}
	return true, s.audit(tx, Actor{ID: "center"}, "task.automatically_recovered", t.ID, fmt.Sprintf("%s; prior_run=%s; retry=%d/%d", r.Kind, r.ID, t.Retries, t.MaxRetries))
}

// RecoverCenter fences validation processes from a previous center lifetime.
// It never assumes that an orphaned process disappeared with its parent.
func (s *Service) RecoverCenter(ctx context.Context) error {
	return s.DB.Update(ctx, func(tx *store.Tx) error {
		runs, e := store.List[domain.Run](tx, "run")
		if e != nil {
			return e
		}
		for _, r := range runs {
			if r.NodeID != "center" || !active(r) {
				continue
			}
			var t domain.Task
			if e = tx.Get("task", r.TaskID, &t); e != nil {
				return e
			}
			p, e := getProject(tx)
			if e != nil {
				return e
			}
			owns := t.CurrentRunID == r.ID && t.Generation == r.Generation
			if owns {
				before := r.ElapsedSeconds
				s.settle(&p, &t, &r, r.GrantSeconds, true)
				if e = settleRunGoal(tx, t, r, r.ElapsedSeconds-before, 0); e != nil {
					return e
				}
			}
			r.State = "lost"
			r.Version++
			r.Detail = "中心已重启；旧验证进程需确认停止"
			r.LeaseUntil = s.Now()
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
				if e = tx.Put("project", p.ID, p); e != nil {
					return e
				}
			}
			if e = s.audit(tx, Actor{ID: "center"}, "run.recovery_required", r.ID, r.Detail); e != nil {
				return e
			}
		}
		return nil
	})
}

func (s *Service) ConfirmStopped(ctx context.Context, a Actor, key, id string, req domain.StopConfirmation) (json.RawMessage, error) {
	if e := owner(a); e != nil {
		return nil, e
	}
	if strings.TrimSpace(req.Evidence) == "" {
		return nil, domain.Fail("invalid_input", "需要实际进程检查记录")
	}
	return s.mutate(ctx, a, key, "run.confirm-stopped."+id, req, func(tx *store.Tx) (any, error) {
		var r domain.Run
		if e := tx.Get("run", id, &r); e != nil {
			return nil, e
		}
		if e := version(r.Version, req.ExpectedVersion); e != nil {
			return nil, e
		}
		if r.State != "lost" || r.Quiescent {
			return nil, domain.Fail("conflict", "仅允许确认失联且待核对的Run")
		}
		r.Quiescent = true
		r.State = "stopped"
		r.Version++
		r.Detail = req.Evidence
		now := s.Now()
		r.FinishedAt = &now
		var t domain.Task
		if e := tx.Get("task", r.TaskID, &t); e != nil {
			return nil, e
		}
		p, e := getProject(tx)
		if e != nil {
			return nil, e
		}
		changed, e := s.recoverStopped(tx, p, &t, r)
		if e != nil {
			return nil, e
		}
		if changed {
			t.Version++
		}
		if e := tx.Put("run", id, r); e != nil {
			return nil, e
		}
		if changed {
			if e := tx.Put("task", t.ID, t); e != nil {
				return nil, e
			}
		}
		if t.State == "cancelled" {
			if e := releaseResources(tx, t.ID); e != nil {
				return nil, e
			}
		}
		return r, s.audit(tx, a, "run.stop_confirmed", id, req.Evidence)
	})
}

func (s *Service) TaskBudget(ctx context.Context, a Actor, key, id string, req domain.BudgetRequest) (json.RawMessage, error) {
	if e := owner(a); e != nil {
		return nil, e
	}
	return s.mutate(ctx, a, key, "task.budget."+id, req, func(tx *store.Tx) (any, error) {
		var t domain.Task
		if e := tx.Get("task", id, &t); e != nil {
			return nil, e
		}
		if e := version(t.Version, req.ExpectedVersion); e != nil {
			return nil, e
		}
		if e := requireQuiescence(tx, t.ID); e != nil {
			return nil, e
		}
		if t.State == "cancelled" || t.State == "integrated" || t.CurrentRunID != "" || t.ReservedSeconds != 0 {
			return nil, domain.Fail("conflict", "仅允许在执行停止并完成结算后调整预算")
		}
		if strings.TrimSpace(req.Reason) == "" || (req.BudgetSeconds == nil && req.MaxRepairs == nil && req.MaxRetries == nil) {
			return nil, domain.Fail("invalid_input", "请明确指定需要调整的预算字段和理由")
		}
		beforeBudget, beforeRepairs, beforeRetries := t.BudgetSeconds, t.MaxRepairs, t.MaxRetries
		if req.ClearTimeLimit && (req.BudgetSeconds == nil || *req.BudgetSeconds != 0 || beforeBudget <= 0) {
			return nil, domain.Fail("invalid_input", "解除既有累计时限需要明确提供零时限")
		}
		if req.BudgetSeconds != nil {
			next := *req.BudgetSeconds
			if next < 0 || next > domain.MaxTaskBudgetSeconds ||
				(next > 0 && next < t.UsedSeconds+t.ReservedSeconds) {
				return nil, domain.Fail("invalid_input", "新累计时限必须覆盖已使用额度，且不得超出允许范围")
			}
			if next == 0 && beforeBudget > 0 && !req.ClearTimeLimit {
				return nil, domain.Fail("invalid_input", "解除既有正数累计时限需要 Owner 明确确认")
			}
			// Zero means no cumulative time limit, even with positive usage. Keeping
			// an existing zero allowance cannot add authority.
			t.BudgetSeconds = next
		}
		if req.MaxRepairs != nil {
			if e := domain.ValidateOwnerTaskCount("max_repairs", "自动修复轮数", *req.MaxRepairs, t.Repairs, domain.MaxOwnerTaskRepairs); e != nil {
				return nil, e
			}
			t.MaxRepairs = *req.MaxRepairs
		}
		if req.MaxRetries != nil {
			if e := domain.ValidateOwnerTaskCount("max_retries", "瞬态重试次数", *req.MaxRetries, t.Retries, domain.MaxOwnerTaskRetries); e != nil {
				return nil, e
			}
			t.MaxRetries = *req.MaxRetries
		}
		if t.CodexPilotNodeID != "" && (t.MaxRepairs != 0 || t.MaxRetries != 0) {
			return nil, domain.Fail("invalid_input", "Codex 内测单次执行任务的 max_repairs（修复轮数）和 max_retries（重试次数）均只允许 0；不能通过调整预算增加领取机会")
		}
		if e := advanceScopeBudgetVersion(tx, t); e != nil {
			return nil, e
		}
		t.Version++
		if e := tx.Put("task", id, t); e != nil {
			return nil, e
		}
		return t, s.audit(tx, a, "task.budget", id, fmt.Sprintf("累计时限 %ds -> %ds; 修复上限 %d -> %d; 重试上限 %d -> %d; 已用 %ds / 修复 %d / 重试 %d 保留; %s",
			beforeBudget, t.BudgetSeconds, beforeRepairs, t.MaxRepairs, beforeRetries, t.MaxRetries, t.UsedSeconds, t.Repairs, t.Retries, req.Reason))
	})
}

func (s *Service) ProjectBudget(ctx context.Context, a Actor, key string, req domain.BudgetRequest) (json.RawMessage, error) {
	if e := owner(a); e != nil {
		return nil, e
	}
	return nil, domain.Fail("deprecated", "project lifetime budget removed; used/reserved seconds are cumulative statistics")
}

func requireQuiescence(tx *store.Tx, taskID string) error {
	return requireQuiescenceExceptDSHResume(tx, taskID, "")
}

func requireQuiescenceExceptDSHResume(tx *store.Tx, taskID, resumeRunID string) error {
	runs, e := store.List[domain.Run](tx, "run")
	if e != nil {
		return e
	}
	for _, r := range runs {
		if (taskID == "" || r.TaskID == taskID) && !r.Quiescent && (active(r) || r.State == "lost") {
			return domain.Fail("conflict", "旧执行尚未确认停止")
		}
	}
	return requireDSHResumeQuiescence(tx, taskID, resumeRunID)
}

// Old budget holds did not record which allowance caused them. Do not infer an
// automatic migration from exhausted project telemetry. An explicit versioned
// Owner resume may retire such a hold only after the remaining fences pass.
func verifyLegacyBudgetResume(tx *store.Tx, t *domain.Task) error {
	if t.HoldReason != "budget" {
		return nil
	}
	p, e := getProject(tx)
	if e != nil {
		return e
	}
	if p.TotalBudgetSeconds <= 0 || p.UsedSeconds+p.ReservedSeconds < p.TotalBudgetSeconds {
		return nil
	}
	if t.CurrentCandidateID != "" {
		var c domain.Candidate
		if e = tx.Get("candidate", t.CurrentCandidateID, &c); e != nil {
			return e
		}
		// Existing publication intents retain their independent reconciliation.
		if c.State == "landing" || c.State == "reconciling" {
			return nil
		}
	}
	if p.Paused || t.ReservedSeconds != 0 || taskTimeExhausted(tx, *t) || t.Retries >= t.MaxRetries {
		return domain.Fail("budget", "legacy hold requires remaining task budget and bounded retries with settled execution")
	}
	if e = goalGate(tx, t, false); e != nil {
		return e
	}
	runs, e := store.List[domain.Run](tx, "run")
	if e != nil {
		return e
	}
	retry := false
	currentFound := t.CurrentRunID == ""
	for _, r := range runs {
		if r.TaskID != t.ID {
			continue
		}
		if !r.Quiescent || active(r) || r.FinishedAt == nil {
			return domain.Fail("conflict", "legacy hold requires authentic terminal stop and settlement evidence")
		}
		if r.ID == t.CurrentRunID {
			currentFound = true
			if r.Generation != t.Generation {
				return domain.Fail("authorization_changed", "legacy execution generation changed")
			}
		}
		if r.Generation == t.Generation {
			if r.AuthorizationVersion != t.AuthorizationVersion || r.PolicyVersion != p.PolicyVersion || !grantedGoalAuthority(tx, t, r) {
				return domain.Fail("authorization_changed", "legacy execution authority changed")
			}
			retry = r.State == "stopped" || r.State == "lost" || r.State == "failed"
		}
	}
	if !currentFound {
		return domain.Fail("conflict", "legacy hold requires the original Run stop evidence")
	}
	if retry {
		t.Retries++
	}
	return nil
}
