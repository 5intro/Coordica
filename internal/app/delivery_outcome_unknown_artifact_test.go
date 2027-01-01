package app

import (
	"context"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// A handoff can record a valid material receipt yet still lack process-stop
// evidence. A later bare stop confirmation must not erase the earlier
// receipt or turn the material into a verified final stopped snapshot.
func TestDeliveryUnknownStopConfirmationRetainsEarlierArtifactButBlocksReuse(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	source := deliveryFixtureClaim(t, f, "source-unknown")
	head, ar := deliveryFixtureArtifact(t, f, source, "uncertain-private.txt")
	changed := 1
	initial := domain.CompleteRequest{Generation: source.Run.Generation, Status: "stopped", Quiescent: false, Head: string(head), ArtifactID: ar.ID, DeliveryOutcome: &domain.DeliveryOutcomeReport{Outcome: "needs_verification", ProcessState: "unknown", ArtifactState: "uploaded", ChangedFiles: &changed, RemainingItems: []string{"tests"}}}
	raw, err := f.s.Complete(ctx, f.node, "unknown-original", source.Run.ID, initial)
	r := itDecode[domain.Run](t, raw, err)
	task := f.snapshot(t).Tasks[0]
	if r.Quiescent || task.DeliveryOutcome == nil || task.DeliveryOutcome.ArtifactID != ar.ID || !task.DeliveryOutcome.Holding || task.DeliveryOutcome.CanResume {
		t.Fatalf("unknown stop not fenced: run=%+v outcome=%+v", r, task.DeliveryOutcome)
	}
	raw, err = f.s.Complete(ctx, f.node, "later-stop-only", source.Run.ID, domain.CompleteRequest{Generation: source.Run.Generation, Status: "stopped", Quiescent: true, DeliveryOutcome: &domain.DeliveryOutcomeReport{Outcome: "blocked", ProcessState: "stopped", ArtifactState: "none", RemainingItems: []string{"acceptance"}}})
	r = itDecode[domain.Run](t, raw, err)
	task = f.snapshot(t).Tasks[0]
	if !r.Quiescent || task.DeliveryOutcome == nil || task.DeliveryOutcome.ArtifactID != ar.ID || task.DeliveryOutcome.Head != string(head) || !task.DeliveryOutcome.Holding || task.DeliveryOutcome.CanResume || task.DeliveryOutcome.ContinuationState != "waiting_stop_evidence" {
		t.Fatalf("later stop lost prior material or made it reusable: run=%+v outcome=%+v", r, task.DeliveryOutcome)
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		var retained domain.DeliveryOutcomeStatus
		if err := tx.Get("delivery_outcome_history", source.Run.ID, &retained); err != nil {
			return err
		}
		if retained.ArtifactID != ar.ID || retained.Head != string(head) || !retained.Holding {
			t.Fatalf("earlier material receipt history lost: %+v", retained)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.w.ResumeDelivery(ctx, f.owner, "must-not-resume-uncertain", task.ID, domain.DeliveryResumeRequest{ExpectedVersion: task.Version, SourceRunID: source.Run.ID, ExpectedHead: string(head), Reason: "Only stop known, not final worktree"}); err == nil {
		t.Fatal("bare stop confirmation implicitly approved a possibly incomplete earlier snapshot")
	}
	project, err := f.s.Project(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.ProjectAction(ctx, f.owner, "pause-for-update", "pause", domain.VersionRequest{ExpectedVersion: project.Version}); err != nil {
		t.Fatal(err)
	}
	readiness := f.s.UpdateReadiness(ctx, "download", true, true)
	found := false
	for _, block := range readiness.Blockers {
		if block.Code == "delivery_outcome_unsettled" {
			found = true
		}
	}
	if readiness.Ready || !found {
		t.Fatalf("paused project opened update before final stop/material evidence: %+v", readiness)
	}
}
