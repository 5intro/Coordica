package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func rejectedDecisionFixture(t *testing.T, pureEvidence bool) (*itFixture, domain.Task, domain.Candidate, domain.Run) {
	t.Helper()
	f := newITFixture(t)
	ctx := context.Background()
	start := f.snapshot(t).Tasks[0]
	raw, err := f.s.BindTaskRouting(ctx, f.owner, "directed-decision-fixture", start.ID, domain.TaskRoutingRequest{
		ExpectedVersion: start.Version, DevelopmentNodeID: f.node.NodeID, ReviewNodeID: f.node.NodeID, MergeNodeID: "center", Reason: "Keep fixture on original host"})
	_ = itDecode[domain.Task](t, raw, err)
	// Reproduce a migrated zero-repair task while preserving existing grant.
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var task domain.Task
		if e := tx.Get("task", start.ID, &task); e != nil {
			return e
		}
		task.MaxRepairs = 0
		if pureEvidence {
			task.MaxRetries = task.Retries
		}
		return tx.Put("task", task.ID, task)
	}); err != nil {
		t.Fatal(err)
	}
	f.implement(t, "src/feature.txt")
	c := f.candidate(t)
	a := f.claim(t, "review")
	v := domain.Review{Candidate: c.Commit, Verdict: "changes_requested", Summary: "Actual fixture code needs revision", Findings: []string{"Actual source defect"}}
	if pureEvidence {
		v.Verdict, v.Summary, v.Findings = "blocked", "Missing independent observation", []string{}
		v.Recovery = &domain.RecoveryHint{Category: "evidence_missing", Reason: "Missing observation"}
	}
	_, err = f.s.Complete(ctx, f.node, "decision-review", a.Run.ID, domain.CompleteRequest{Generation: a.Run.Generation,
		Status: "succeeded", Quiescent: true, SessionID: "fixture-review", Review: testReview(a, v)})
	if err != nil {
		t.Fatal(err)
	}
	return f, f.snapshot(t).Tasks[0], f.candidate(t), a.Run
}

func exactRepairRequest(d domain.RepairDecision) domain.VersionRequest {
	return domain.VersionRequest{ExpectedVersion: d.TaskVersion, RepairCandidate: &domain.RepairCandidateFence{
		CandidateID: d.CandidateID, CandidateVersion: d.CandidateVersion, CandidateCommit: d.CandidateCommit,
		AuthorizationVersion: d.AuthorizationVersion, ReviewRunID: d.ReviewRunID, TargetNodeID: d.TargetNodeID,
	}}
}

func containsRepairOption(d domain.RepairDecision, action string) bool {
	for _, opt := range d.Options {
		if opt.Action == action && opt.Available {
			return true
		}
	}
	return false
}

func TestOwnerRepairDecisionZeroLastAndExhaustedStayOnOriginalHost(t *testing.T) {
	ctx := context.Background()
	f, task, c, review := rejectedDecisionFixture(t, false)
	// A migrated persisted decision must become historical only when the
	// exact Owner resume really succeeds, even if budget adjustment advances
	// its source task version first.
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		return tx.Put("decision", "old-repair-decision", domain.Decision{ID: "old-repair-decision", Version: 1, SourceKind: "task", SourceID: task.ID, SourceVersion: task.Version, DocumentVersion: task.GoalVersion, Kind: "human_decision", Status: "open"})
	}); err != nil {
		t.Fatal(err)
	}
	snap := f.snapshot(t)
	d := snap.RepairDecisions[task.ID]
	if d.Reason != "repair_limit_zero" || !d.Inbox || !d.AuthorizationCurrent || !d.StopConfirmed ||
		d.CandidateCommit != c.Commit || d.TargetNodeID != f.node.NodeID || d.SourceNodeID != f.node.NodeID || d.ReviewRunID != review.ID ||
		d.ReviewVerdict != "changes_requested" || !containsRepairOption(d, "edit_budget") || containsRepairOption(d, "resume") || d.RemainingRepairs != 0 {
		t.Fatal("misleading migrated zero-budget decision", d)
	}
	oldRequest := exactRepairRequest(d)
	if _, err := f.s.TaskAction(ctx, f.owner, "zero-resume", task.ID, "resume", oldRequest); err == nil {
		t.Fatal("resume without explicit repair authority")
	}
	if !reflect.DeepEqual(snap.Tasks, f.snapshot(t).Tasks) {
		t.Fatal("rejected resume mutated task")
	}
	// Use the existing public budget contract, compatible with both required
	// legacy fields and additive optional field implementations.
	var budget domain.BudgetRequest
	raw, _ := json.Marshal(map[string]any{"expected_version": task.Version, "budget_seconds": task.BudgetSeconds,
		"max_repairs": 1, "max_retries": task.MaxRetries, "reason": "Owner grants exactly one additional repair"})
	if err := json.Unmarshal(raw, &budget); err != nil {
		t.Fatal(err)
	}
	data, err := f.s.TaskBudget(ctx, f.owner, "add-one", task.ID, budget)
	afterBudget := itDecode[domain.Task](t, data, err)
	if afterBudget.HoldReason != "human_decision" || afterBudget.Repairs != 0 || afterBudget.MaxRepairs != 1 ||
		afterBudget.CurrentCandidateID != c.ID || afterBudget.AuthorizationVersion != task.AuthorizationVersion || afterBudget.ApprovedVersion != task.ApprovedVersion {
		t.Fatal("budget mutation automatically resumed or changed authorization", afterBudget)
	}
	if _, err := f.s.TaskAction(ctx, f.owner, "stale-task-version", task.ID, "resume", oldRequest); err == nil {
		t.Fatal("old decision after budget update was accepted")
	}
	d = f.snapshot(t).RepairDecisions[task.ID]
	if d.Reason != "repair_available" || d.RemainingRepairs != 1 || !containsRepairOption(d, "resume") {
		t.Fatal("last authorized repair not exposed", d)
	}
	staleCandidate := exactRepairRequest(d)
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var current domain.Candidate
		if e := tx.Get("candidate", c.ID, &current); e != nil {
			return e
		}
		current.Version++
		return tx.Put("candidate", c.ID, current)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.TaskAction(ctx, f.owner, "stale-candidate-version", task.ID, "resume", staleCandidate); err == nil {
		t.Fatal("candidate changed without task version; stale UI resume accepted")
	}
	d = f.snapshot(t).RepairDecisions[task.ID]
	badAuth := exactRepairRequest(d)
	badAuth.RepairCandidate.AuthorizationVersion++
	if _, err := f.s.TaskAction(ctx, f.owner, "wrong-authority", task.ID, "resume", badAuth); err == nil {
		t.Fatal("wrong candidate authorization was accepted")
	}
	badNode := exactRepairRequest(d)
	badNode.RepairCandidate.TargetNodeID = "foreign-fixture"
	if _, err := f.s.TaskAction(ctx, f.owner, "wrong-original-node", task.ID, "resume", badNode); err == nil {
		t.Fatal("new decision implicitly rerouted to another host")
	}
	// Malformed source stop information holds the current candidate and must
	// be repaired independently of code or budget.
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var r domain.Run
		if e := tx.Get("run", review.ID, &r); e != nil {
			return e
		}
		r.Quiescent = false
		return tx.Put("run", r.ID, r)
	}); err != nil {
		t.Fatal(err)
	}
	withoutStop := f.snapshot(t).RepairDecisions[task.ID]
	if withoutStop.Reason != "stop_unconfirmed" || withoutStop.StopConfirmed || containsRepairOption(withoutStop, "resume") || containsRepairOption(withoutStop, "edit_budget") {
		t.Fatal("unknown stop presented as repairable", withoutStop)
	}
	if _, err := f.s.TaskAction(ctx, f.owner, "no-stop", task.ID, "resume", exactRepairRequest(d)); err == nil {
		t.Fatal("unknown stop bypass")
	}
	if _, err := f.s.TaskAction(ctx, f.owner, "no-stop-legacy", task.ID, "resume", domain.VersionRequest{ExpectedVersion: d.TaskVersion}); err == nil {
		t.Fatal("old request bypassed absent stop evidence")
	}
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var r domain.Run
		if e := tx.Get("run", review.ID, &r); e != nil {
			return e
		}
		r.Quiescent = true
		return tx.Put("run", r.ID, r)
	}); err != nil {
		t.Fatal(err)
	}
	d = f.snapshot(t).RepairDecisions[task.ID]
	req := exactRepairRequest(d)
	data, err = f.s.TaskAction(ctx, f.owner, "resume-once", task.ID, "resume", req)
	resumed := itDecode[domain.Task](t, data, err)
	if resumed.Repairs != 1 || resumed.Retries != task.Retries || resumed.State != "ready" || resumed.HoldReason != "" || resumed.DevelopmentNodeID != f.node.NodeID ||
		resumed.AuthorizationVersion != task.AuthorizationVersion || resumed.ApprovedVersion != task.ApprovedVersion {
		t.Fatal("resume changed approval, routing or counters incorrectly", resumed)
	}
	replay, err := f.s.TaskAction(ctx, f.owner, "resume-once", task.ID, "resume", req)
	if err != nil || !reflect.DeepEqual(data, replay) {
		t.Fatal("lost response retry did not replay the same result", err)
	}
	if _, err := f.s.TaskAction(ctx, f.owner, "duplicate-click", task.ID, "resume", req); err == nil {
		t.Fatal("duplicate click consumed second allowance")
	}
	snap = f.snapshot(t)
	if _, ok := snap.RepairDecisions[task.ID]; ok {
		t.Fatal("already queued repair remains a decision")
	}
	if snap.Tasks[0].Repairs != 1 {
		t.Fatal("repair charged twice")
	}
	for _, decision := range snap.Decisions {
		if decision.ID == "old-repair-decision" && decision.Status != "resolved" {
			t.Fatal("old decision was not closed with history preserved", decision)
		}
	}
	audited := false
	for _, event := range snap.Events {
		audited = audited || (event.Kind == "task.fixed_repair_resumed" && event.ObjectID == task.ID &&
			strings.Contains(event.Detail, c.ID) && strings.Contains(event.Detail, f.node.NodeID))
	}
	if !audited {
		t.Fatal("exact source and original host not recorded in audit")
	}
	sf := &serviceFixture{s: f.s, owner: f.owner, node: f.node}
	other := sf.recoveryNode(t, "Other host fixture", 1)
	if got := sf.recoveryClaim(t, other, "other-node-does-not-claim-repair", recoveryCapabilities("codex")); got != nil {
		t.Fatal("another node was admitted to the original repair")
	}
	next := f.claim(t, "implement")
	if next.Run.Base != c.Commit || next.Run.NodeID != f.node.NodeID || next.Task.Repairs != 1 || next.Candidate == nil || next.Candidate.ID != c.ID {
		t.Fatal("repair did not inherit fixed original candidate", next)
	}
	bundle, err := f.w.InputBundle(ctx, next.Run)
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(t.TempDir(), "repair")
	if err = f.g.CloneSnapshot(ctx, bundle, gitops.OID(next.Run.Base), workspace); err != nil {
		t.Fatal(err)
	}
	if b, e := os.ReadFile(filepath.Join(workspace, "src", "feature.txt")); e != nil || string(b) != "implemented\n" {
		t.Fatal("original work lost", e)
	}
	if err = os.WriteFile(filepath.Join(workspace, "src", "repair.txt"), []byte("repaired\n"), 0600); err != nil {
		t.Fatal(err)
	}
	head, err := f.g.CommitAll(ctx, workspace, "bounded repair", gitops.Identity{})
	if err != nil {
		t.Fatal(err)
	}
	materialPath := filepath.Join(t.TempDir(), "implementation.bundle")
	if _, err = f.g.CreateBundle(ctx, workspace, gitops.OID(next.Run.Base), head, materialPath); err != nil {
		t.Fatal(err)
	}
	material, err := os.Open(materialPath)
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := f.s.UploadArtifact(ctx, f.node, next.Run.ID, material)
	material.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.Complete(ctx, f.node, "repair-implementation", next.Run.ID, domain.CompleteRequest{Generation: next.Run.Generation, Status: "succeeded", Head: string(head), ArtifactID: artifact.ID, SessionID: "repair-session", Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	currentSnapshot := f.snapshot(t)
	var newCandidate domain.Candidate
	for _, candidate := range currentSnapshot.Candidates {
		if candidate.ID == currentSnapshot.Tasks[0].CurrentCandidateID {
			newCandidate = candidate
		}
	}
	if newCandidate.ID == "" || newCandidate.ID == c.ID || newCandidate.State != "reviewing" {
		t.Fatal("new candidate not ready", newCandidate)
	}
	a := f.claim(t, "review")
	_, err = f.s.Complete(ctx, f.node, "final-negative-review", a.Run.ID, domain.CompleteRequest{
		Generation: a.Run.Generation, Status: "succeeded", Quiescent: true, SessionID: "second-review",
		Review: testReview(a, domain.Review{Candidate: newCandidate.Commit, Verdict: "changes_requested", Summary: "Another actual fixture issue", Findings: []string{"Remaining source issue"}}),
	})
	if err != nil {
		t.Fatal(err)
	}
	d = f.snapshot(t).RepairDecisions[task.ID]
	if d.Reason != "repair_budget_exhausted" || d.RepairsUsed != 1 || d.RemainingRepairs != 0 || d.CandidateID != newCandidate.ID ||
		containsRepairOption(d, "resume") || !containsRepairOption(d, "edit_budget") {
		t.Fatal("exhaustion after last repair not distinguished", d)
	}
	if err := f.s.DB.View(ctx, func(tx *store.Tx) error {
		var original domain.Review
		if e := tx.Get("review_receipt", review.ID, &original); e != nil {
			return e
		}
		if original.Candidate != c.Commit || original.Verdict != "changes_requested" {
			t.Fatal("original issue/receipt was overwritten")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRepairDecisionPureEvidenceNeverOffersCodeBudget(t *testing.T) {
	f, task, c, _ := rejectedDecisionFixture(t, true)
	snap := f.snapshot(t)
	d := snap.RepairDecisions[task.ID]
	if d.Reason != "evidence_missing" || d.CandidateCommit != c.Commit || !containsRepairOption(d, "inspect_candidate") || containsRepairOption(d, "edit_budget") || containsRepairOption(d, "resume") {
		t.Fatal("external evidence presented as a code issue", d)
	}
	if _, err := f.s.TaskAction(context.Background(), f.owner, "no-evidence-repair", task.ID, "resume", exactRepairRequest(d)); err == nil {
		t.Fatal("pure evidence recovered by spending repair allowance")
	}
	if !reflect.DeepEqual(snap.Tasks, f.snapshot(t).Tasks) {
		t.Fatal("pure evidence altered task")
	}
	if err := f.s.DB.Update(context.Background(), func(tx *store.Tx) error {
		var candidate domain.Candidate
		if e := tx.Get("candidate", c.ID, &candidate); e != nil {
			return e
		}
		candidate.Review.Recovery = nil
		if e := tx.Put("review_receipt", candidate.Review.RunID, *candidate.Review); e != nil {
			return e
		}
		if e := tx.Put("candidate", c.ID, candidate); e != nil {
			return e
		}
		task.MaxRepairs = 1
		return tx.Put("task", task.ID, task)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.TaskAction(context.Background(), f.owner, "legacy-empty-review", task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version}); err == nil {
		t.Fatal("legacy review without concrete findings consumed code repair")
	}
}

func TestRepairDecisionDistinguishesAuthorizationEnvironmentAndDiagnosis(t *testing.T) {
	f, task, c, review := rejectedDecisionFixture(t, false)
	ctx := context.Background()
	updateTask := func(change func(*domain.Task)) {
		t.Helper()
		if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
			var current domain.Task
			if err := tx.Get("task", task.ID, &current); err != nil {
				return err
			}
			change(&current)
			return tx.Put("task", current.ID, current)
		}); err != nil {
			t.Fatal(err)
		}
	}
	updateTask(func(v *domain.Task) { v.AuthorizationVersion++ })
	if got := f.snapshot(t).RepairDecisions[task.ID]; got.Reason != "authorization_changed" || got.AuthorizationCurrent {
		t.Fatal("stale task authority not identified", got)
	}
	updateTask(func(v *domain.Task) {
		v.AuthorizationVersion = task.AuthorizationVersion
		v.HoldReason = "failure_assessment"
	})
	if got := f.snapshot(t).RepairDecisions[task.ID]; got.Reason != "failure_diagnosis" || got.Inbox || containsRepairOption(got, "resume") {
		t.Fatal("diagnosis projected as executable Owner decision", got)
	}
	updateTask(func(v *domain.Task) { v.HoldReason = "human_decision" })
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var n domain.Node
		if err := tx.Get("node", f.node.NodeID, &n); err != nil {
			return err
		}
		n.Platform = "windows-amd64"
		n.ExecutionPreflightVersion = domain.ExecutionPreflightVersion
		n.ExecutionPreflights = []domain.ExecutionPreflightReceipt{{Tool: "codex", Role: "implement", Code: "windows_sandbox_config", Ready: false}}
		return tx.Put("node", n.ID, n)
	}); err != nil {
		t.Fatal(err)
	}
	if got := f.snapshot(t).RepairDecisions[task.ID]; got.Reason != "execution_environment" || got.CandidateID != c.ID || !containsRepairOption(got, "inspect_agent") || containsRepairOption(got, "resume") {
		t.Fatal("preflight failure presented as a repair authorization", got)
	}
	// A missing immutable review receipt is separately visible.
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Delete("review_receipt", review.ID) }); err != nil {
		t.Fatal(err)
	}
	if got := f.snapshot(t).RepairDecisions[task.ID]; got.Reason != "evidence_missing" || containsRepairOption(got, "edit_budget") {
		t.Fatal("missing review evidence presented as repairable code", got)
	}
}
