package app

import (
	"context"
	"reflect"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestPublicationSchedulerHoldPersistsAndDoesNotSpendExecution(t *testing.T) {
	ctx := context.Background()
	f, first, second := publicationFairnessFixture(t)
	now := time.Now().UTC()
	f.s.Now = func() time.Time { return now }
	original := f.snapshot(t)
	itGit(t, f.g.GitPath, f.remote, "update-ref", "-d", "refs/heads/main")
	if err := f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got := f.candidateForTask(t, first.TaskID)
	hold := got.IntegrationHold
	if hold == nil || hold.Stage != "pre_intent_query" || hold.CandidateID != first.ID || hold.Commit != first.Commit || hold.CandidateVersion != first.Version || hold.Failures != 1 || !hold.RetryAt.After(now) || hold.IntentID != "" {
		t.Fatalf("incorrect read failure hold: %+v", hold)
	}
	if f.candidateForTask(t, second.TaskID).State != "reviewing" {
		t.Fatal("local work did not continue")
	}
	f.w = &Integrator{Service: f.s, Git: f.g}
	for i := 0; i < 4; i++ {
		if err := f.w.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if actual := f.candidateForTask(t, first.TaskID).IntegrationHold; !reflect.DeepEqual(actual, hold) {
		t.Fatalf("repeated ticks or restart changed hold before retry: %+v vs %+v", hold, actual)
	}
	if err := f.s.DB.View(ctx, func(tx *store.Tx) error {
		ops, err := store.List[domain.Intent](tx, "intent")
		if err != nil {
			return err
		}
		if len(ops) != 0 {
			t.Fatalf("a read failure created a remote write: %+v", ops)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	after := f.snapshot(t)
	for _, task := range original.Tasks {
		if task.ID == first.TaskID {
			for _, current := range after.Tasks {
				if current.ID == task.ID && (current.Retries != task.Retries || current.Repairs != task.Repairs || current.Generation != task.Generation) {
					t.Fatalf("hold consumed task execution budget: %+v", current)
				}
			}
		}
	}
	itGit(t, f.g.GitPath, f.remote, "update-ref", "refs/heads/main", first.Main)
	// Existing Owner recovery explicitly verifies the repository now instead of
	// waiting for backoff. This must unblock the original candidate, not rebuild.
	now = now.Add(3 * time.Second) // Existing Owner manual recheck minimum interval.
	issue, err := f.w.RetryRepositoryNetwork(ctx, f.owner)
	if err != nil || issue != nil {
		t.Fatalf("explicit repository recovery failed: %+v / %v", issue, err)
	}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got = f.candidateForTask(t, first.TaskID)
	if got.State != "landed" || got.Commit != first.Commit || got.IntegrationHold != nil {
		t.Fatalf("original candidate did not land after explicit recovery: %+v", got)
	}
}

// The remote still showing the old ref after a lost write response is NOT
// conclusive negative evidence; a delayed receive-pack request may still apply.
func TestPublicationSchedulerUnknownOldRefNeverResubmits(t *testing.T) {
	ctx := context.Background()
	f, first, second := publicationFairnessFixture(t)
	now := time.Now().UTC()
	f.s.Now = func() time.Time { return now }
	in := domain.Intent{ID: "op_unknown_old_fixture", CandidateID: first.ID, Expected: first.Main, Desired: first.Commit, State: "dispatching", CreatedAt: now}
	if e := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var c domain.Candidate
		if e := tx.Get("candidate", first.ID, &c); e != nil {
			return e
		}
		c.State = "landing"
		if e := tx.Put("candidate", c.ID, c); e != nil {
			return e
		}
		return tx.Put("intent", in.ID, in)
	}); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 4; i++ {
		f.w = &Integrator{Service: f.s, Git: f.g}
		_ = f.w.Tick(ctx)
		now = now.Add(3 * time.Minute)
	}
	if got := f.candidateForTask(t, second.TaskID); got.State != "reviewing" {
		t.Fatal("local validation starved behind unknown old ref", got.State)
	}
	got := f.candidateForTask(t, first.TaskID)
	if got.State != "reconciling" || got.IntegrationHold == nil || got.IntegrationHold.Stage != "remote_write_unknown" || got.IntegrationHold.IntentID != in.ID || got.IntegrationHold.CandidateVersion != got.Version {
		t.Fatal("missing exact unresolved intent hold", got)
	}
	actual, e := f.g.Query(ctx, f.remote, "refs/heads/main")
	if e != nil || string(actual) != in.Expected {
		t.Fatal("unknown intent was resubmitted", actual, e)
	}
	if e = f.s.DB.View(ctx, func(tx *store.Tx) error {
		all, e := store.List[domain.Intent](tx, "intent")
		if e != nil {
			return e
		}
		if len(all) != 1 || all[0].ID != in.ID || all[0].State != "unknown" {
			t.Fatal("new write or lost intent", all)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

// An unchanged main after an uncertain write is not proof of non-application.
// Keep the original intent even across restart and when another ready candidate
// could otherwise publish; no extra write or task retry is authorized.
func TestPublicationSchedulerUnknownWriteWithUnchangedMainNeverResends(t *testing.T) {
	ctx := context.Background()
	f, first, second := publicationFairnessFixture(t)
	if err := f.w.validate(ctx, second); err != nil {
		t.Fatal(err)
	}
	second = f.candidateForTask(t, second.TaskID)
	a := f.claim(t, "review")
	if a.Run.CandidateID != second.ID {
		t.Fatal("unexpected review candidate")
	}
	if _, err := f.s.Complete(ctx, f.node, ID("second-review_"), a.Run.ID, domain.CompleteRequest{Generation: a.Run.Generation, Status: "succeeded", SessionID: "second-review", Quiescent: true, Review: testReview(a, domain.Review{Candidate: second.Commit, Verdict: "approve", Summary: "Second candidate approved", Findings: []string{}})}); err != nil {
		t.Fatal(err)
	}
	if got := f.candidateForTask(t, second.TaskID); got.State != "ready_to_land" {
		t.Fatalf("second ready fixture unavailable: %s", got.State)
	}
	now := time.Now().UTC()
	f.s.Now = func() time.Time { return now }
	in := domain.Intent{ID: "op_unknown_not_confirmed_fixture", CandidateID: first.ID, Expected: first.Main, Desired: first.Commit, State: "dispatching", CreatedAt: now}
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var c domain.Candidate
		if err := tx.Get("candidate", first.ID, &c); err != nil {
			return err
		}
		c.State = "landing"
		if err := tx.Put("candidate", c.ID, c); err != nil {
			return err
		}
		return tx.Put("intent", in.ID, in)
	}); err != nil {
		t.Fatal(err)
	}
	// No push is executed by this test. Model the durable crash boundary before
	// the caller obtained a remote result and poll across the full backoff.
	for i := 0; i < 3; i++ {
		now = now.Add(3 * time.Minute)
		f.w = &Integrator{Service: f.s, Git: f.g}
		_ = f.w.Tick(ctx)
	}
	if err := f.s.DB.View(ctx, func(tx *store.Tx) error {
		ops, err := store.List[domain.Intent](tx, "intent")
		if err != nil {
			return err
		}
		if len(ops) != 1 || ops[0].ID != in.ID || ops[0].State != "unknown" {
			t.Fatalf("old outcome inferred or duplicate intent created: %+v", ops)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if actual, err := f.g.Query(ctx, f.remote, "refs/heads/main"); err != nil || actual != f.b {
		t.Fatalf("uncertain original or later candidate was pushed: %s / %v", actual, err)
	}
	if got := f.candidateForTask(t, first.TaskID); got.IntegrationHold == nil || got.IntegrationHold.IntentID != in.ID || got.IntegrationHold.Stage != "remote_write_unknown" {
		t.Fatalf("missing original unknown intent diagnostic: %+v", got)
	}
	if got := f.candidateForTask(t, second.TaskID); got.IntegrationHold == nil || got.IntegrationHold.Code != "publication_barrier" || got.IntegrationHold.IntentID != "" || got.State != "ready_to_land" {
		t.Fatalf("independent publisher not fenced: %+v", got)
	}
}
