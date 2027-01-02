package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestContinuousPlanningUsesDelegatedApprovalAfterBinding(t *testing.T) {
	ctx := context.Background()
	f, g := continuousFixture(t)
	other := f.recoveryNode(t, "second host", 1)
	settings := f.snapshot(t).Automation
	if !settings.Enabled || !settings.AutoApproveTasks {
		t.Fatal("fixture lacks explicit delegation")
	}
	w := &PlanningWorker{Service: f.s, Executor: resultExecutor(continuousResult(g))}
	if err := w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	rs := continuousRuns(t, f)
	if len(rs) != 1 || rs[0].State != "succeeded" || len(rs[0].TaskIDs) != 1 {
		t.Fatal(rs)
	}
	var task domain.Task
	if err := f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("task", rs[0].TaskIDs[0], &task) }); err != nil {
		t.Fatal(err)
	}
	if task.State != "ready" || task.ApprovedVersion != task.Version || task.DevelopmentNodeID != g.NodeID || task.WorkShareID != g.WorkShareID || task.LeaderApproval == nil || task.LeaderApproval.PlanningRunID != rs[0].ID || task.LeaderApproval.AutomationVersion != settings.Version || task.CurrentRunID != "" {
		t.Fatal("continuous work not delegated and bound", task)
	}
	if a := f.recoveryClaim(t, other, "not-original", recoveryCapabilities("codex")); a != nil {
		t.Fatal("other host took work", a)
	}
	if a := f.claim(t, "automatic-next-stage"); a == nil || a.Task.ID != task.ID || a.Run.NodeID != g.NodeID {
		t.Fatal("original host didn't claim", a)
	}
	if err := w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(continuousRuns(t, f)) != 1 {
		t.Fatal("duplicate planning event")
	}
}

func TestIntegratorClaimsFixedReviewBeforeUnrelatedRepositoryBackoff(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	sf := &serviceFixture{s: f.s, owner: f.owner, node: f.node}
	reviewer := sf.recoveryNode(t, "independent reviewer", 1)
	task := f.snapshot(t).Tasks[0]
	raw, err := f.s.BindTaskRouting(ctx, f.owner, "route-review", task.ID, domain.TaskRoutingRequest{ExpectedVersion: task.Version, DevelopmentNodeID: f.node.NodeID, ReviewNodeID: reviewer.NodeID, Reason: "bind independent review"})
	_ = itDecode[domain.Task](t, raw, err)
	f.implement(t, "src/feature.txt")
	candidate := f.candidate(t)
	raw, err = f.s.CreateTask(ctx, f.owner, "unrelated-task", domain.Task{Title: "Another feature", Description: "Independent change", Acceptance: "Tests pass", AllowedPaths: []string{"src/second.txt"}, Tool: "codex", BudgetSeconds: 200, MaxRunSeconds: 60, MaxRepairs: 1, DevelopmentNodeID: reviewer.NodeID})
	other := itDecode[domain.Task](t, raw, err)
	raw, err = f.s.TaskAction(ctx, f.owner, "approve-other", other.ID, "approve", domain.VersionRequest{ExpectedVersion: other.Version})
	_ = itDecode[domain.Task](t, raw, err)
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		return tx.Put(repositoryHealthKind, repositoryHealthID, domain.RepositoryNetworkIssue{Code: "tls_certificate", Stage: "claim_baseline", LastAttempt: f.s.Now(), RetryAt: f.s.Now().Add(time.Hour), Failures: 1})
	}); err != nil {
		t.Fatal(err)
	}
	req := domain.ClaimRequest{ReviewContractVersion: domain.ReviewContractVersion, AssignmentContextVersion: domain.AssignmentContextVersion, Capabilities: recoveryCapabilities("codex")}
	raw, err = f.w.Claim(ctx, reviewer, "review-with-repo-offline", req)
	a := itDecode[*domain.Assignment](t, raw, err)
	if a == nil || a.Run.Kind != "review" || a.Run.Base != candidate.Commit || a.Run.NodeID != reviewer.NodeID {
		t.Fatal("fixed review was blocked by unrelated work", a)
	}
	replay, err := f.w.Claim(ctx, reviewer, "review-with-repo-offline", req)
	if err != nil || string(replay) != string(raw) {
		t.Fatal("lost response did not replay", err)
	}
	_, err = f.s.Complete(ctx, reviewer, "review-changes", a.Run.ID, domain.CompleteRequest{Generation: a.Run.Generation, Status: "succeeded", Quiescent: true, Review: testReview(*a, domain.Review{Candidate: candidate.Commit, Verdict: "changes_requested", Summary: "Fix the feature", Findings: []string{"Fix feature"}})})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Delete(repositoryHealthKind, repositoryHealthID) }); err != nil {
		t.Fatal(err)
	}
	raw, err = f.w.Claim(ctx, f.node, "original-repair", req)
	repair := itDecode[*domain.Assignment](t, raw, err)
	if repair == nil || repair.Run.Kind != "implement" || repair.Run.Base != candidate.Commit || repair.Run.NodeID != f.node.NodeID || repair.Task.Repairs != 1 || repair.Task.ID != task.ID {
		t.Fatal("didn't automatically continue original candidate", repair)
	}
	raw, err = f.w.Claim(ctx, reviewer, "next-independent-task", req)
	next := itDecode[*domain.Assignment](t, raw, err)
	if next == nil || next.Run.Kind != "implement" || next.Task.ID != other.ID {
		t.Fatal("review-only probe blocked fresh work", next)
	}
}

// The original review is a real, stopped, contract-negotiated Run. Its
// synthetic candidate and finding contain no external model interaction.
func TestScopedProductDefectReviewAutomatesOriginalRepair(t *testing.T) {
	for _, tc := range []struct {
		name, path            string
		exhausted, wantRepair bool
	}{
		{"within-original-scope", "src/report/widget.go", false, true},
		{"outside-original-scope", "src/runtime/widget.go", false, false},
		{"unlocated", "", false, false},
		{"exhausted", "src/report/widget.go", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			f, source := failureFixture(t)
			task := source.SourceTask
			rules := domain.ReviewRules{Version: 1, Base: strings.Repeat("a", 40), Files: []domain.ReviewRuleFile{}, Changed: []string{}}
			rules.Digest = domain.ReviewRulesDigest(rules)
			c := domain.Candidate{ID: "fixed-review-scope", Version: 1, TaskID: task.ID, SourceRunID: source.SourceRunID, State: "reviewing", Main: rules.Base, Head: strings.Repeat("b", 40), Commit: strings.Repeat("c", 40), AuthorizationVersion: task.AuthorizationVersion, PolicyVersion: source.PolicyVersion, BaselineVersion: task.BaselineVersion, BaselineDigest: task.BaselineDigest, ReviewRules: &rules}
			if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
				if err := tx.Delete("failure_assessment", source.ID); err != nil {
					return err
				}
				var r domain.Run
				if err := tx.Get("run", source.SourceRunID, &r); err != nil {
					return err
				}
				r.State, r.Head = "succeeded", c.Head
				if err := tx.Put("run", r.ID, r); err != nil {
					return err
				}
				task.State, task.HoldReason, task.CurrentCandidateID, task.DevelopmentNodeID = "awaiting_integration", "", c.ID, f.node.NodeID
				task.Version++
				if tc.exhausted {
					task.Repairs = task.MaxRepairs
				}
				if err := tx.Put("candidate", c.ID, c); err != nil {
					return err
				}
				return tx.Put("task", task.ID, task)
			}); err != nil {
				t.Fatal(err)
			}
			a := f.claim(t, "structured-review")
			if a == nil || a.Run.Kind != "review" {
				t.Fatal(a)
			}
			v := negativeLedgerReview(*a)
			v.Issues[0].Path = tc.path
			v.Recovery = &domain.RecoveryHint{Category: "product_defect", Reason: "A concrete defect on the fixed reviewed candidate"}
			if err := ledgerComplete(f, *a, "typed-defect", v); err != nil {
				t.Fatal(err)
			}
			var got domain.Task
			if err := f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("task", task.ID, &got) }); err != nil {
				t.Fatal(err)
			}
			if tc.wantRepair {
				if got.State != "ready" || got.HoldReason != "" || got.Repairs != task.Repairs+1 || got.DevelopmentNodeID != task.DevelopmentNodeID || got.CurrentCandidateID != "" {
					t.Fatal("bounded original repair was not made ready", got)
				}
				if len(failureCases(t, f.s)) != 0 {
					t.Fatal("unnecessary Leader assessment")
				}
				if next := f.claim(t, "fixed-repair"); next == nil || next.Task.ID != task.ID || next.Run.Base != c.Commit || next.Run.NodeID != f.node.NodeID {
					t.Fatal("fixed input lost", next)
				}
			} else if got.Repairs != task.Repairs || got.State == "ready" || got.HoldReason == "" {
				t.Fatal("uncertain/outside/exhausted review granted work", got)
			}
			// Replayed result cannot spend a second repair or create a new task.
			if err := ledgerComplete(f, *a, "typed-defect", v); err != nil {
				t.Fatal(err)
			}
			if len(f.snapshot(t).Tasks) != 2 {
				t.Fatal("review created duplicate work")
			}
		})
	}
}

// A review that cannot be claimed (an old Runner cannot negotiate its
// structured contract) must not eat a claim key or starve independent work.
func TestFixedReviewProbeFallsThroughWhenIncompatible(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	f.implement(t, "src/feature.txt")
	candidate := f.candidate(t)
	raw, err := f.s.CreateTask(ctx, f.owner, "independent-ready", domain.Task{Title: "Independent", Description: "Independent change", Acceptance: "Tests pass", AllowedPaths: []string{"src/second.txt"}, Tool: "codex", BudgetSeconds: 200, MaxRunSeconds: 60, MaxRepairs: 1})
	other := itDecode[domain.Task](t, raw, err)
	raw, err = f.s.TaskAction(ctx, f.owner, "approve-independent", other.ID, "approve", domain.VersionRequest{ExpectedVersion: other.Version})
	_ = itDecode[domain.Task](t, raw, err)
	req := domain.ClaimRequest{Capabilities: recoveryCapabilities("codex")}
	raw, err = f.w.Claim(ctx, f.node, "old-contract-new-work", req)
	a := itDecode[*domain.Assignment](t, raw, err)
	if a == nil || a.Run.Kind != "implement" || a.Task.ID != other.ID {
		t.Fatal("incompatible review starved compatible work", a)
	}
	replay, err := f.w.Claim(ctx, f.node, "old-contract-new-work", req)
	if err != nil || string(replay) != string(raw) {
		t.Fatal("ordinary fallback lost idempotence", err)
	}
	if latest := f.candidateForTask(t, candidate.TaskID); latest.State != "reviewing" || latest.Review != nil || latest.Commit != candidate.Commit {
		t.Fatal("incompatible review changed the candidate", latest)
	}
}
