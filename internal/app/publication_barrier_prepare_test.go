package app

import (
	"context"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func TestPublicationSchedulerUnknownAllowsAcceptedIndependentPreparationAndReview(t *testing.T) {
	ctx := context.Background()
	f, first, second := acceptedPublicationFairnessFixture(t, false)
	now := time.Now().UTC()
	f.s.Now = func() time.Time { return now }
	attempted := 1
	in := domain.Intent{ID: "op_pending_accepted_fixture", CandidateID: first.ID, Expected: first.Main, Desired: first.Commit, State: "unknown", CreatedAt: now, Publication: &domain.PublicationObservation{ExpectedCommit: first.Main, DesiredCommit: first.Commit, PushAttempts: &attempted}}
	if e := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var c domain.Candidate
		if e := tx.Get("candidate", first.ID, &c); e != nil {
			return e
		}
		c.State = "reconciling"
		if e := tx.Put("candidate", c.ID, c); e != nil {
			return e
		}
		return tx.Put("intent", in.ID, in)
	}); e != nil {
		t.Fatal(e)
	}
	_ = f.w.Tick(ctx)
	if got := f.candidateForTask(t, second.TaskID); got.State != "prechecking" || got.Main != first.Main || got.Commit == "" {
		t.Fatalf("independent accepted candidate was not prepared: %+v", got)
	}
	// Restart: local validation and review can proceed under the same
	// unresolved remote intent, without new writes or repair allowance.
	f.w = &Integrator{Service: f.s, Git: f.g}
	if e := f.w.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	second = f.candidateForTask(t, second.TaskID)
	if second.State != "reviewing" {
		t.Fatalf("independent validation did not advance: %s", second.State)
	}
	a := f.claim(t, "review")
	if a.Run.CandidateID != second.ID {
		t.Fatal("unexpected review candidate")
	}
	if _, e := f.s.Complete(ctx, f.node, ID("review-independent-"), a.Run.ID, domain.CompleteRequest{Generation: a.Run.Generation, Status: "succeeded", SessionID: "review-independent", Quiescent: true, Review: testReview(a, domain.Review{Candidate: second.Commit, Verdict: "approve", Summary: "Independent approved", Findings: []string{}})}); e != nil {
		t.Fatal(e)
	}
	_ = f.w.Tick(ctx)
	got := f.candidateForTask(t, second.TaskID)
	if got.State != "ready_to_land" || got.IntegrationHold == nil || got.IntegrationHold.Code != "publication_barrier" || got.IntegrationHold.BlockingCandidateID != first.ID {
		t.Fatalf("ready second candidate not fenced: %+v", got)
	}
	h := f.candidateForTask(t, first.TaskID).IntegrationHold
	if h == nil || h.Publication == nil || h.Publication.ObservedCommit != first.Main || h.Publication.PushAttempts == nil || *h.Publication.PushAttempts != 1 || h.Publication.ReconcileAttempts != 1 || h.Publication.LastReconcileAt == nil {
		t.Fatalf("incorrect durable observation: %+v", h)
	}
	now = now.Add(3 * time.Minute)
	f.w = &Integrator{Service: f.s, Git: f.g}
	_ = f.w.Tick(ctx)
	if e := f.s.DB.View(ctx, func(tx *store.Tx) error {
		is, e := store.List[domain.Intent](tx, "intent")
		if e != nil {
			return e
		}
		if len(is) != 1 || is[0].ID != in.ID || is[0].State != "unknown" || is[0].Publication == nil || is[0].Publication.ReconcileAttempts != 2 || is[0].Publication.PushAttempts == nil || *is[0].Publication.PushAttempts != 1 {
			t.Fatalf("intent replay or observation reset: %+v", is)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	actual, e := f.g.Query(ctx, f.remote, "refs/heads/main")
	if e != nil || string(actual) != first.Main {
		t.Fatalf("unknown intent replayed: %s %v", actual, e)
	}
	// Simulate remote acknowledgment restored. The previously tested B is
	// now based on old main and cannot be published without rebuilding.
	if _, e = f.g.Publish(ctx, f.w.repo(), f.remote, "refs/heads/main", gitops.OID(first.Main), gitops.OID(first.Commit)); e != nil {
		t.Fatal(e)
	}
	now = now.Add(3 * time.Minute)
	if e = f.w.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	if got := f.candidateForTask(t, first.TaskID); got.State != "landed" {
		t.Fatal(got.State)
	}
	if e = f.w.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	got = f.candidateForTask(t, second.TaskID)
	if got.State != "accepted" || got.Review != nil || got.Commit != "" {
		t.Fatalf("stale B approval retained: %+v", got)
	}
}

func TestPublicationSchedulerExplicitUnintegratedDependencyWaitsBeforePrepare(t *testing.T) {
	ctx := context.Background()
	f, first, second := acceptedPublicationFairnessFixture(t, false)
	now := time.Now().UTC()
	f.s.Now = func() time.Time { return now }
	in := domain.Intent{ID: "op_dependency_fixture", CandidateID: first.ID, Expected: first.Main, Desired: first.Commit, State: "unknown", CreatedAt: now}
	if e := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var c domain.Candidate
		if e := tx.Get("candidate", first.ID, &c); e != nil {
			return e
		}
		c.State = "reconciling"
		if e := tx.Put("candidate", c.ID, c); e != nil {
			return e
		}
		var task domain.Task
		if e := tx.Get("task", second.TaskID, &task); e != nil {
			return e
		}
		task.Dependencies = []string{first.TaskID}
		if e := tx.Put("task", task.ID, task); e != nil {
			return e
		}
		return tx.Put("intent", in.ID, in)
	}); e != nil {
		t.Fatal(e)
	}
	_ = f.w.Tick(ctx)
	got := f.candidateForTask(t, second.TaskID)
	if got.State != "accepted" || got.Commit != "" || got.IntegrationHold == nil || got.IntegrationHold.Code != "publication_dependency" || got.IntegrationHold.DependencyTaskID != first.TaskID {
		t.Fatalf("dependency advanced or missing diagnostic: %+v", got)
	}
}
