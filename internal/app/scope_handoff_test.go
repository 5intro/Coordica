package app

import (
	"errors"
	"testing"

	"coordica/internal/domain"
)

func scopeHandoffFixture(t *testing.T) (*serviceFixture, domain.Task, domain.ScopeAssessment) {
	t.Helper()
	f, w, a, v := scopeFixture(t)
	task := stopScope(t, f, a)
	w.Executor = resultExecutor(scopeResult(task, v))
	if err := w.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	proposal := f.snapshot(t).ScopeRequests[0]
	if proposal.State != "awaiting_owner" {
		t.Fatal(proposal.State)
	}
	return f, task, proposal
}

func TestScopePauseCannotBypassPendingDecision(t *testing.T) {
	ctx := t.Context()
	f, task, proposal := scopeHandoffFixture(t)
	var conflict *domain.Error
	version := domain.VersionRequest{ExpectedVersion: task.Version}
	_, err := f.s.TaskAction(ctx, f.owner, "pause", task.ID, "pause", version)
	if !errors.As(err, &conflict) || conflict.Code != "conflict" {
		t.Fatal("ordinary pause replaced pending scope decision", err)
	}
	if _, err := f.s.TaskAction(ctx, f.owner, "resume", task.ID, "resume", version); err == nil || f.claim(t, "legacy") != nil {
		t.Fatal("resumed without scope decision")
	}
	if _, err := f.s.ResolveScopeRequest(ctx, f.owner, "deny", proposal.ID, domain.ScopeResolutionRequest{
		ExpectedVersion: proposal.Version, ExpectedTaskVersion: task.Version, Action: "deny", Reason: "Stay within original scope",
	}); err != nil {
		t.Fatal("original decision should remain actionable", err)
	}
}

func TestScopeBudgetChangeRequiresFreshOwnerDecision(t *testing.T) {
	ctx := t.Context()
	f, task, proposal := scopeHandoffFixture(t)
	for _, action := range []string{"deny", "approve"} {
		raw, err := f.s.TaskBudget(ctx, f.owner, "budget before "+action, task.ID, domain.BudgetRequest{
			ExpectedVersion: task.Version, BudgetSeconds: new(task.BudgetSeconds + 1000),
			MaxRetries: new(task.MaxRetries + 1), MaxRepairs: &task.MaxRepairs, Reason: "Allow another attempt",
		})
		task = decodeTest[domain.Task](t, raw, err)
		req := domain.ScopeResolutionRequest{ExpectedVersion: proposal.Version, ExpectedTaskVersion: task.Version, Action: action, Reason: "Owner reviewed"}
		if _, err = f.s.ResolveScopeRequest(ctx, f.owner, "stale "+action, proposal.ID, req); err == nil {
			t.Fatal("stale scope decision accepted")
		}
		req.ExpectedVersion = f.snapshot(t).ScopeRequests[0].Version
		raw, err = f.s.ResolveScopeRequest(ctx, f.owner, "fresh "+action, proposal.ID, req)
		proposal = decodeTest[domain.ScopeAssessment](t, raw, err)
		task.Version = proposal.TaskVersion
	}
	if proposal.State != "consumed" {
		t.Fatal("scope decision stranded after budget edit")
	}
}

func TestScopeLostContinuationNeedsExplicitResume(t *testing.T) {
	ctx := t.Context()
	f, task, proposal := scopeHandoffFixture(t)
	if _, err := f.s.ResolveScopeRequest(ctx, f.owner, "approve after scope", proposal.ID, domain.ScopeResolutionRequest{
		ExpectedVersion: proposal.Version, ExpectedTaskVersion: task.Version, Action: "approve", Reason: "Owner approved",
	}); err != nil {
		t.Fatal(err)
	}
	req := domain.ClaimRequest{Capabilities: recoveryCapabilities("codex"), AssignmentContextVersion: domain.AssignmentContextVersion, ScopeContinuationVersion: 1}
	claim := func(key string) *domain.Assignment {
		t.Helper()
		raw, err := f.s.Claim(ctx, f.node, key, req, proposal.Preservation.Base)
		return decodeTest[*domain.Assignment](t, raw, err)
	}
	continued := claim("actual")
	if continued == nil || continued.ScopeContinuation == nil {
		t.Fatal("missing continuation")
	}
	f.expireRecoveryRun(t, continued.Run)
	f.confirmRecoveryStop(t, continued.Run.ID, "owner stop")
	if claim("another") != nil {
		t.Fatal("stop confirmation alone replayed a previous workspace")
	}
	var held domain.Task
	for _, q := range f.snapshot(t).Tasks {
		if q.ID == task.ID {
			held = q
		}
	}
	if held.HoldReason != "human_decision" || held.CurrentRunID != "" || held.Retries != continued.Task.Retries {
		t.Fatal("lost continuation did not wait for Owner")
	}
	if _, err := f.s.TaskAction(ctx, f.owner, "explicit resume", task.ID, "resume", domain.VersionRequest{ExpectedVersion: held.Version}); err != nil {
		t.Fatal(err)
	}
	if f.claim(t, "legacy") != nil {
		t.Fatal("old Runner can discard preservation")
	}
	next := claim("confirmed")
	if next == nil || next.Run.Generation != continued.Run.Generation+1 || next.ScopeContinuation == nil ||
		next.ScopeContinuation.OriginalRunID != proposal.RunID || next.Run.NodeID != continued.Run.NodeID {
		t.Fatal("explicit same-node continuation not restored")
	}
}
