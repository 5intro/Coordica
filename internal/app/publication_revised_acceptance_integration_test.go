package app

import (
	"context"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

// The second result really descends from an unlanded fixed C after a versioned
// acceptance revision, not just from M. An unrelated unknown intent must not
// prevent its preparation or discard its source proof, but must prevent a write.
func TestPublicationBarrierPreservesRevisedCandidateAuthority(t *testing.T) {
	ctx := context.Background()
	f, first, old := acceptedPublicationFairnessFixture(t, false)
	if err := f.w.prepare(ctx, old); err != nil {
		t.Fatal(err)
	}
	old = f.candidateForTask(t, old.TaskID)
	if err := f.w.validate(ctx, old); err != nil {
		t.Fatal(err)
	}
	old = f.candidateForTask(t, old.TaskID)
	r := f.claim(t, "review")
	if r.Run.CandidateID != old.ID {
		t.Fatal("unexpected review candidate", r.Run)
	}
	if _, err := f.s.Complete(ctx, f.node, "combined-block-review", r.Run.ID, domain.CompleteRequest{Generation: r.Run.Generation, Status: "succeeded", Quiescent: true, Review: testReview(r, domain.Review{Candidate: old.Commit, Verdict: "blocked", Summary: "Scope-specific acceptance change", Findings: []string{"Fix revised criterion"}})}); err != nil {
		t.Fatal(err)
	}
	current := func() (domain.Task, domain.Candidate) {
		snap := f.snapshot(t)
		for _, task := range snap.Tasks {
			if task.ID != old.TaskID {
				continue
			}
			for _, cand := range snap.Candidates {
				if cand.ID == task.CurrentCandidateID {
					return task, cand
				}
			}
			return task, domain.Candidate{}
		}
		t.Fatal("task lost")
		return domain.Task{}, domain.Candidate{}
	}
	task, old := current()
	raw, err := ReviseTaskAcceptance(ctx, f.s, f.owner, "combined-revise", task.ID, acceptanceRevisionRequest(task, old))
	revised := itDecode[domain.Task](t, raw, err)
	if _, err = f.s.TaskAction(ctx, f.owner, "combined-resume", task.ID, "resume", domain.VersionRequest{ExpectedVersion: revised.Version}); err != nil {
		t.Fatal(err)
	}
	repair := deliveryFixtureClaim(t, f, "combined-claim")
	if repair.Run.Base != old.Commit || repair.Run.DeliveryMain != old.Main {
		t.Fatal("wrong work lineage", repair.Run)
	}
	head, ar := deliveryFixtureArtifact(t, f, repair, "combined-revised.txt")
	zero, changed := 0, 1
	if _, err = f.s.Complete(ctx, f.node, "combined-deliver", repair.Run.ID, domain.CompleteRequest{Generation: repair.Run.Generation, Status: "succeeded", Quiescent: true, Head: string(head), ArtifactID: ar.ID, DeliveryOutcome: &domain.DeliveryOutcomeReport{Outcome: "delivered", DiagnosticCode: "agent_reported_delivered", ProcessState: "stopped", ProcessExitCode: &zero, ChangedFiles: &changed, ArtifactState: "uploaded"}}); err != nil {
		t.Fatal(err)
	}
	task, next := current()
	if next.State != "accepted" || next.Base != old.Main || next.Head != string(head) {
		t.Fatal("invalid revised candidate", next)
	}
	in := domain.Intent{ID: "op_combined_unknown", CandidateID: first.ID, Expected: first.Main, Desired: first.Commit, State: "unknown", CreatedAt: f.s.Now(), Publication: &domain.PublicationObservation{ExpectedCommit: first.Main, DesiredCommit: first.Commit}}
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		first.State = "reconciling"
		if e := tx.Put("candidate", first.ID, first); e != nil {
			return e
		}
		return tx.Put("intent", in.ID, in)
	}); err != nil {
		t.Fatal(err)
	}
	_ = f.w.Tick(ctx)
	_, prepared := current()
	if prepared.State != "prechecking" || prepared.ID != next.ID || prepared.Base != old.Main || prepared.Main != old.Main {
		t.Fatal("independent revised candidate starved or relabeled", prepared)
	}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	_, prepared = current()
	if prepared.State != "reviewing" {
		t.Fatal("local validation blocked", prepared)
	}
	review := f.claim(t, "review")
	if review.Run.CandidateID != next.ID || review.Run.AuthorizationVersion != revised.AuthorizationVersion || review.Run.Base != prepared.Commit {
		t.Fatal("review not on revised fixed material", review.Run)
	}
	if _, err = f.s.Complete(ctx, f.node, "combined-reviewed", review.Run.ID, domain.CompleteRequest{Generation: review.Run.Generation, Status: "succeeded", Quiescent: true, Review: testReview(review, domain.Review{Candidate: prepared.Commit, Verdict: "approve", Summary: "Revised work checked", Findings: []string{}})}); err != nil {
		t.Fatal(err)
	}
	_ = f.w.Tick(ctx)
	_, ready := current()
	if ready.State != "ready_to_land" || ready.IntegrationHold == nil || ready.IntegrationHold.Code != "publication_barrier" || ready.IntegrationHold.BlockingCandidateID != first.ID {
		t.Fatal("serialized write fence lost", ready)
	}
	if actual, e := f.g.Query(ctx, f.remote, "refs/heads/main"); e != nil || string(actual) != first.Main {
		t.Fatal("unexpected write", actual, e)
	}
	// The A acknowledgment arrives. B's earlier approval is now stale; new
	// preparation must retain C/M authority and recheck against new main.
	if _, err = f.g.Publish(ctx, f.w.repo(), f.remote, "refs/heads/main", gitops.OID(first.Main), gitops.OID(first.Commit)); err != nil {
		t.Fatal(err)
	}
	now := f.s.Now().Add(3 * time.Minute)
	f.s.Now = func() time.Time { return now }
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	_, stale := current()
	if stale.State != "accepted" || stale.Review != nil || stale.Commit != "" || stale.Base != old.Main {
		t.Fatal("stale B review reused", stale)
	}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	_, fresh := current()
	if fresh.State != "prechecking" || fresh.Main != first.Commit || fresh.Base != old.Main || fresh.Head != string(head) || fresh.Review != nil {
		t.Fatal("revised source lost on fresh preparation", fresh)
	}
}
