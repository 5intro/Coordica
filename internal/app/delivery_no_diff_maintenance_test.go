package app

import (
	"os"
	"path/filepath"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func TestStationaryEmptyDeclaredDeliveryPreservesOriginalEvidence(t *testing.T) {
	ctx := t.Context()
	f := newITFixture(t)
	source := deliveryFixtureClaim(t, f, "no-diff-source")
	input, e := f.w.InputBundle(ctx, source.Run)
	if e != nil {
		t.Fatal(e)
	}
	work := filepath.Join(t.TempDir(), "work")
	if e = f.g.CloneSnapshot(ctx, input, gitops.OID(source.Run.Base), work); e != nil {
		t.Fatal(e)
	}
	// This intentionally empty Git commit is a synthetic dishonest report
	// fixture, never a product-generated continuation commit.
	itGit(t, f.g.GitPath, work, "-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "synthetic empty candidate")
	head := gitops.OID(itGit(t, f.g.GitPath, work, "rev-parse", "HEAD"))
	path := filepath.Join(t.TempDir(), "artifact.bundle")
	if _, e = f.g.CreateBundle(ctx, work, gitops.OID(source.Run.Base), head, path); e != nil {
		t.Fatal(e)
	}
	file, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	ar, e := f.s.UploadArtifact(ctx, f.node, source.Run.ID, file)
	file.Close()
	if e != nil {
		t.Fatal(e)
	}
	zero, one := 0, 1
	_, e = f.s.Complete(ctx, f.node, "empty-declaration", source.Run.ID, domain.CompleteRequest{Generation: source.Run.Generation, Status: "succeeded", Quiescent: true, Head: string(head), ArtifactID: ar.ID, DeliveryOutcome: &domain.DeliveryOutcomeReport{Outcome: "delivered", DiagnosticCode: "agent_reported_delivered", ProcessState: "stopped", ProcessExitCode: &zero, ChangedFiles: &one, ArtifactState: "uploaded"}})
	if e != nil {
		t.Fatal(e)
	}
	if e = f.w.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	snap := f.snapshot(t)
	task := snap.Tasks[0]
	candidate := f.candidate(t)
	if task.DeliveryOutcome == nil || !task.DeliveryOutcome.Holding || task.DeliveryOutcome.ContinuationState != "waiting_no_diff_evidence" || candidate.State != "accepted" {
		t.Fatal("no-diff declaration not held")
	}
	if _, e = f.s.ProjectAction(ctx, f.owner, "empty-pause", "pause", domain.VersionRequest{ExpectedVersion: snap.Project.Version}); e != nil {
		t.Fatal(e)
	}
	if r := f.s.UpdateReadiness(ctx, "activation", true, true); !r.Ready {
		t.Fatalf("static no-diff evidence not preserved: %+v", r)
	}
	if e = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var evidence emptyDeliveryReceipt
		if e := tx.Get("delivery_no_diff_hold", source.Run.ID, &evidence); e != nil {
			return e
		}
		evidence.ArtifactID = "wrong"
		return tx.Put("delivery_no_diff_hold", source.Run.ID, evidence)
	}); e != nil {
		t.Fatal(e)
	}
	if r := f.s.UpdateReadiness(ctx, "activation", true, true); r.Ready {
		t.Fatal("mismatched derived receipt admitted")
	}
}
