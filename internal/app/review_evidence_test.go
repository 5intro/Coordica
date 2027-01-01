package app

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestFixedReviewEvidenceMatchesStoredReceiptsAndRedacts(t *testing.T) {
	f := newITFixture(t)
	ctx := context.Background()
	f.implement(t, "src/feature.txt")
	c := f.candidate(t)
	raw := "CHECK_SUCCESS_SENTINEL\npassword=fixture-secret\nAuthorization: Bearer fixture-bearer-value\n" + strings.Repeat("long ", 2000)
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var run domain.Run
		if err := tx.Get("run", c.CheckRunID, &run); err != nil {
			return err
		}
		run.CheckResults[0].Output = raw
		c.Checks[0].Output = raw
		if err := tx.Put("run", run.ID, run); err != nil {
			return err
		}
		return tx.Put("candidate", c.ID, c)
	}); err != nil {
		t.Fatal(err)
	}
	a := f.claim(t, "review")
	v := a.ReviewEvidence
	if v == nil || v.Source == nil || v.Source.ID != c.SourceRunID || v.Validation == nil || v.Validation.ID != c.CheckRunID ||
		v.Commit != c.Commit || v.CheckPlanDigest != c.CheckPlan.Digest || !v.Source.Quiescent || !v.Validation.Quiescent || len(v.Missing) > 0 || len(v.Checks) != 1 {
		t.Fatal("missing authentic source/check evidence", v)
	}
	if v.Checks[0].Passed != true || v.Checks[0].ExitCode != 0 || !v.Checks[0].PreviewIncomplete || !strings.Contains(v.Checks[0].OutputPreview, "CHECK_SUCCESS_SENTINEL") || v.Checks[0].StoredOutputBytes != len(raw) {
		t.Fatal("incomplete evidence", v.Checks)
	}
	wire, _ := json.Marshal(a)
	if (strings.Contains(string(wire), "fixture-secret") || strings.Contains(string(wire), "fixture-bearer-value")) || a.Candidate.Checks[0].Output != "" {
		t.Fatal("review assignment leaked raw output")
	}
	expanded, err := f.s.ReadReviewEvidenceFile(ctx, f.node, a.Run.ID)
	if err != nil || expanded.ReviewRunID != a.Run.ID || expanded.Generation != a.Run.Generation ||
		expanded.Evidence.Validation == nil || expanded.Evidence.Validation.ID != c.CheckRunID ||
		len(expanded.Evidence.Checks) != 1 || len(expanded.Evidence.Checks[0].OutputPreview) <= len(v.Checks[0].OutputPreview) ||
		(strings.Contains(expanded.Evidence.Checks[0].OutputPreview, "fixture-secret") || strings.Contains(expanded.Evidence.Checks[0].OutputPreview, "fixture-bearer-value")) || expanded.Evidence.Checks[0].StoredOutputSHA256 != v.Checks[0].StoredOutputSHA256 {
		t.Fatal("authorized expanded evidence mismatch", err, expanded)
	}
	sf := &serviceFixture{s: f.s, owner: f.owner, node: f.node}
	foreign := sf.recoveryNode(t, "Other reviewer", 1)
	if _, err = f.s.ReadReviewEvidenceFile(ctx, foreign, a.Run.ID); err == nil {
		t.Fatal("other node read fixed evidence")
	}
	if _, err = f.s.ReadReviewEvidenceFile(ctx, f.owner, a.Run.ID); err == nil {
		t.Fatal("owner token used on review grant route")
	}
	refetched, err := f.s.RunContext(ctx, f.node, a.Run.ID)
	if err != nil || !reflect.DeepEqual(refetched.ReviewEvidence, v) {
		t.Fatal("live grant refetch mismatch", err, refetched.ReviewEvidence)
	}
	// Mismatched plan must never be reported as successful evidence.
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var run domain.Run
		if e := tx.Get("run", c.CheckRunID, &run); e != nil {
			return e
		}
		run.CheckPlanDigest = "wrong-plan"
		return tx.Put("run", run.ID, run)
	}); err != nil {
		t.Fatal(err)
	}
	refetched, err = f.s.RunContext(ctx, f.node, a.Run.ID)
	if err != nil || refetched.ReviewEvidence.Validation != nil || len(refetched.ReviewEvidence.Missing) == 0 {
		t.Fatal("mismatch credited", err, refetched.ReviewEvidence)
	}
	if _, err = f.s.ReadReviewEvidenceFile(ctx, f.node, a.Run.ID); err == nil {
		t.Fatal("mismatched plan expanded")
	}
	if _, err = f.s.RevokeNode(ctx, f.owner, "revoke-review-evidence", f.node.NodeID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.ReadReviewEvidenceFile(ctx, f.node, a.Run.ID); err == nil {
		t.Fatal("revoked node could refetch evidence")
	}

}

func TestCompletedLegacyBlockedReviewCanReopenSameCandidate(t *testing.T) {
	f := newITFixture(t)
	ctx := context.Background()
	f.implement(t, "src/feature.txt")
	c := f.candidate(t)
	a := f.claim(t, "review")
	_, err := f.s.Complete(ctx, f.node, "legacy-no-hint", a.Run.ID, domain.CompleteRequest{Generation: a.Run.Generation, Status: "succeeded", Quiescent: true, SessionID: "model-fixture", Review: testReview(a, domain.Review{Candidate: c.Commit, Verdict: "blocked", Summary: "Missing external receipts", Findings: []string{}})})
	if err != nil {
		t.Fatal(err)
	}
	before := f.snapshot(t).Tasks[0]
	old := f.candidate(t)
	in := reviewInputRetryRequest(before, old)
	if _, err = RetryReviewEvidence(ctx, f.s, f.node, "denied", before.ID, in); err == nil {
		t.Fatal("node authorized re-review")
	}
	data, err := RetryReviewEvidence(ctx, f.s, f.owner, "retry-evidence", before.ID, in)
	out := itDecode[domain.Task](t, data, err)
	if out.HoldReason != "paused" || out.Retries != before.Retries+1 || out.Repairs != before.Repairs || out.CurrentCandidateID != old.ID || f.candidate(t).Commit != old.Commit || f.candidate(t).Review != nil {
		t.Fatal(out, f.candidate(t))
	}
	if _, err = RetryReviewEvidence(ctx, f.s, f.owner, "stale", before.ID, in); err == nil {
		t.Fatal("duplicate re-review")
	}
	// The immutable prior receipt is not replaced.
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		var v domain.Review
		if e := tx.Get("review_receipt", a.Run.ID, &v); e != nil {
			return e
		}
		if !reflect.DeepEqual(v, *old.Review) {
			t.Fatal("prior receipt lost")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestEvidenceReviewExhaustionDoesNotCreateCodeRepair(t *testing.T) {
	f := newITFixture(t)
	ctx := context.Background()
	f.implement(t, "src/feature.txt")
	c := f.candidate(t)
	a := f.claim(t, "review")
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var task domain.Task
		if err := tx.Get("task", a.Task.ID, &task); err != nil {
			return err
		}
		task.Retries = task.MaxRetries
		return tx.Put("task", task.ID, task)
	}); err != nil {
		t.Fatal(err)
	}
	_, err := f.s.Complete(ctx, f.node, "exhausted", a.Run.ID, domain.CompleteRequest{Generation: a.Run.Generation, Status: "succeeded", Quiescent: true, SessionID: "model-fixture", Review: testReview(a, domain.Review{Candidate: c.Commit, Verdict: "blocked", Summary: "External evidence", Findings: []string{}, Recovery: &domain.RecoveryHint{Category: "evidence_missing", Reason: "Missing receipts"}})})
	if err != nil {
		t.Fatal(err)
	}
	snap := f.snapshot(t)
	task := snap.Tasks[0]
	old := f.candidate(t)
	if task.HoldReason != "human_decision" || task.Repairs != 0 || task.Retries != task.MaxRetries || old.Commit != c.Commit || !strings.Contains(old.Detail, "额度耗尽") {
		t.Fatal(task, old)
	}
	if _, err = f.s.TaskAction(ctx, f.owner, "resume-exhausted", task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version}); err == nil {
		t.Fatal("generic resume consumed code repair")
	}
	if _, err = RetryReviewEvidence(ctx, f.s, f.owner, "retry-exhausted", task.ID, reviewInputRetryRequest(task, old)); err == nil {
		t.Fatal("retry over budget")
	}
	if !reflect.DeepEqual(snap.Tasks, f.snapshot(t).Tasks) {
		t.Fatal("failed recovery mutated task")
	}
}

func TestMixedEvidenceAndCodeFindingRetainsDirectedRepair(t *testing.T) {
	f := newITFixture(t)
	ctx := context.Background()
	start := f.snapshot(t).Tasks[0]
	raw, err := f.s.BindTaskRouting(ctx, f.owner, "directed-review-evidence", start.ID, domain.TaskRoutingRequest{ExpectedVersion: start.Version, DevelopmentNodeID: f.node.NodeID, MergeNodeID: "center", Reason: "Assign fixture"})
	_ = itDecode[domain.Task](t, raw, err)
	f.implement(t, "src/feature.txt")
	c := f.candidate(t)
	a := f.claim(t, "review")
	_, err = f.s.Complete(ctx, f.node, "mixed", a.Run.ID, domain.CompleteRequest{Generation: a.Run.Generation, Status: "succeeded", Quiescent: true, Review: testReview(a, domain.Review{Candidate: c.Commit, Verdict: "changes_requested", Summary: "Real source bug and unavailable observation", Findings: []string{"Fix actual source behavior"}, Recovery: &domain.RecoveryHint{Category: "evidence_missing", Reason: "External receipt unavailable"}})})
	if err != nil {
		t.Fatal(err)
	}
	task := f.snapshot(t).Tasks[0]
	if task.State != "ready" || task.Repairs != 1 || task.Retries != 0 || task.DevelopmentNodeID != f.node.NodeID {
		t.Fatal("mixed review lost directed code fix", task)
	}
	sf := &serviceFixture{s: f.s, owner: f.owner, node: f.node}
	other := sf.recoveryNode(t, "Other", 1)
	if got := sf.recoveryClaim(t, other, "wrong-node", recoveryCapabilities("codex")); got != nil {
		t.Fatal("peer grabbed directed repair")
	}
	next := f.claim(t, "implement")
	if next.Run.Base != c.Commit || next.Run.NodeID != f.node.NodeID || next.Task.Repairs != 1 {
		t.Fatal("repair did not retain source", next)
	}
}
