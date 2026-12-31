package app

import (
	"context"
	"encoding/json"
	"fmt"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// A separate Owner action is the sole operation that changes delegated
// approval authority. Turning it off fences new decisions, never cancels
// already-authorized work or invalidates historical approval receipts.
func (s *Service) ConfigureTaskApprovalAutomation(ctx context.Context, a Actor, key string, in domain.TaskApprovalAutomationRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if in.Enabled == nil {
		return nil, domain.Fail("invalid_input", "explicit task approval enabled/disabled choice required")
	}
	return s.mutate(ctx, a, key, "automation.task_approval", in, func(tx *store.Tx) (any, error) {
		settings, err := automation(tx)
		if err != nil {
			return nil, err
		}
		if err = version(settings.Version, in.ExpectedVersion); err != nil {
			return nil, err
		}
		settings.AutoApproveTasks = *in.Enabled
		settings.Version++
		if err = tx.Put("automation", "current", settings); err != nil {
			return nil, err
		}
		return settings, s.audit(tx, a, "automation.task_approval_configured", "current", fmt.Sprintf("enabled=%t; version=%d; future Leader decisions only", *in.Enabled, settings.Version))
	})
}

// The persisted and settled structured result is the source of a delegated
// approval. Old settings, an incomplete plan or a pending Owner planning
// decision are not approval authority, even if automation remains enabled.
func taskApprovalPolicyDigest(p domain.Project) string {
	return Hash(fmt.Sprintf("%d:%d:%s", p.PolicyVersion, p.TestPolicyVersion, initializationPolicy(p)))
}

func leaderTaskApprovalEnabled(tx *store.Tx, r domain.PlanningRun, d domain.PlanningDocument, p domain.Project, settings domain.AutomationSettings, ready bool) (bool, error) {
	if !ready || !settings.Enabled || !settings.AutoApproveTasks || settings.Version != r.AutomationVersion || p.Paused ||
		r.ID == "" || r.Generation < 1 || r.State != "pending_result" || !r.TreeStopped || !r.Settled || r.GrantSeconds <= 0 ||
		r.StartedAt.IsZero() || r.DocumentVersion != d.Version || r.AuthorizationVersion != d.AuthorizationVersion ||
		d.Status != "admitted" || d.ApprovedVersion != d.Version || d.ApprovedAuthorizationVersion != d.AuthorizationVersion ||
		d.AdmittedDocumentVersion != d.Version || d.AdmittedAuthorizationVersion != d.AuthorizationVersion ||
		r.BaselineVersion < 1 || r.BaselineDigest == "" || r.ApprovalPolicyDigest == "" || r.ApprovalPolicyDigest != taskApprovalPolicyDigest(p) {
		return false, nil
	}
	decisions, err := store.List[domain.Decision](tx, "decision")
	if err != nil {
		return false, err
	}
	for _, decision := range decisions {
		if decision.Status == "open" && decision.SourceKind == "planning_run" && decision.DocumentVersion == d.Version && decision.AuthorizationVersion == d.AuthorizationVersion {
			return false, nil
		}
	}
	return true, nil
}

// Approve only fresh Leader-derived draft records whose actual scope, goal,
// baseline and assignment are safe. This deliberately does not approve an
// Owner's unrelated manual draft or reset a hold, existing approval or Run.
func (s *Service) approveLeaderTask(tx *store.Tx, r domain.PlanningRun, t *domain.Task, p domain.Project, reused bool) (bool, error) {
	return s.recordLeaderTaskApproval(tx, r, t, p, reused, reused, "")
}

func (s *Service) recordLeaderTaskApproval(tx *store.Tx, r domain.PlanningRun, t *domain.Task, p domain.Project, existing, untouchedMapped bool, evaluatedReason string) (bool, error) {
	if t.State != "draft" || t.HoldReason != "" || t.ApprovedVersion != 0 || t.Generation != 0 || t.CurrentRunID != "" || t.CurrentCandidateID != "" ||
		t.ReservedSeconds != 0 || t.UsedSeconds != 0 || t.Repairs != 0 || t.Retries != 0 || t.ScopeContinuation != nil ||
		t.Verification != nil || t.CodexPilotNodeID != "" || t.LeaderApproval != nil ||
		t.BaselineVersion != r.BaselineVersion || t.BaselineDigest != r.BaselineDigest ||
		t.GoalVersion != r.DocumentVersion || t.GoalAuthorizationVersion != r.AuthorizationVersion {
		return false, nil
	}
	// A reused stable mapping can re-evaluate the unchanged original draft,
	// but never silently approve a draft that was edited since its proposal.
	if untouchedMapped && (t.Version != 1 || t.AuthorizationVersion != 1) {
		return false, nil
	}
	if err := validateTaskScope(tx, t.AllowedPaths); err != nil {
		return false, nil
	}
	if err := goalGate(tx, t, false); err != nil {
		return false, nil
	}
	if taskTimeExhausted(tx, *t) {
		return false, nil
	}
	// Respect the existing optional time policy: max_run_seconds=0 is
	// explicitly valid and the default Leader prompt requests it when
	// progress-managed development is enabled. Claim independently
	// reserves a finite grant when required, or negotiates progress leases.
	grant, progressManaged, err := executionGrant(tx, *t, "implement")
	if err != nil {
		return false, err
	}
	if !progressManaged && grant <= 0 {
		return false, nil
	}
	// Task-contract approval is independent of host allocation. In particular
	// an unconfirmed work share remains unconfirmed and cannot claim; never
	// choose or grant a node here.
	node, err := developmentNode(tx, *t)
	if err != nil {
		return false, err
	}
	if node != "" {
		if err = validShareNode(tx, node); err != nil {
			return false, nil
		}
	}
	if err = validTaskRouting(tx, p, *t); err != nil {
		return false, nil
	}
	if existing {
		t.Version++
	}
	t.State, t.ApprovedVersion = "ready", t.Version
	receipt := domain.LeaderTaskApproval{EvaluatedDraft: evaluatedReason != "", PolicyVersion: p.PolicyVersion, TestPolicyVersion: p.TestPolicyVersion, PolicyDigest: r.ApprovalPolicyDigest, PlanningRunID: r.ID, PlanningGeneration: r.Generation, AutomationVersion: r.AutomationVersion,
		TaskVersion: t.Version, AuthorizationVersion: t.AuthorizationVersion, BaselineVersion: t.BaselineVersion, BaselineDigest: t.BaselineDigest,
		GoalVersion: t.GoalVersion, GoalAuthorizationVersion: t.GoalAuthorizationVersion,
		Reason:     "Owner enabled delegated approval; stopped Leader plan validated against exact goal, baseline and bounded task scope",
		ApprovedAt: s.Now()}
	if evaluatedReason != "" {
		receipt.Reason = "Leader 明确评估原草稿：" + evaluatedReason
	}
	t.LeaderApproval = &receipt
	if err = tx.Put("leader_task_approval", fmt.Sprintf("%s:%d", t.ID, t.Version), receipt); err != nil {
		return false, err
	}
	if err = s.audit(tx, Actor{ID: "leader"}, "task.leader_approved", t.ID, fmt.Sprintf("planning_run=%s; generation=%d; automation=%d; task_version=%d; authorization=%d; policy=%d; check_policy=%d; %s", r.ID, r.Generation, r.AutomationVersion, t.Version, t.AuthorizationVersion, p.PolicyVersion, p.TestPolicyVersion, receipt.Reason)); err != nil {
		return false, err
	}
	return true, nil
}
