package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func TestDeliveryResumeFromUnlandedRepairCandidate(t *testing.T) {
	for _, mode := range []string{"current", "legacy", "main-changed", "after-preview", "after-grant", "wrong-candidate"} {
		t.Run(mode, func(t *testing.T) { testDeliveryResumeFromUnlandedRepairCandidate(t, mode) })
	}
}

func testDeliveryResumeFromUnlandedRepairCandidate(t *testing.T, mode string) {
	ctx := context.Background()
	f := newITFixture(t)
	f.implement(t, "src/feature.txt")
	prior := f.candidate(t)
	review := f.claim(t, "review")
	_, err := f.s.Complete(ctx, f.node, "request-fixed-repair", review.Run.ID, domain.CompleteRequest{Generation: review.Run.Generation, Status: "succeeded", Quiescent: true, Review: testReview(review, domain.Review{Candidate: prior.Commit, Verdict: "changes_requested", Summary: "Fix original feature", Findings: []string{"Fix feature"}})})
	if err != nil {
		t.Fatal(err)
	}
	repair := deliveryFixtureClaim(t, f, "claim-fixed-repair")
	if repair.Run.Base != prior.Commit || repair.Run.Base == prior.Main {
		t.Fatalf("fixture must start at unlanded candidate, not main: %+v", repair.Run)
	}
	head, ar := deliveryFixtureArtifact(t, f, repair, "repair-partial.txt")
	zero, changed := 0, 1
	_, err = f.s.Complete(ctx, f.node, "hold-fixed-repair", repair.Run.ID, domain.CompleteRequest{
		Generation: repair.Run.Generation, Status: "succeeded", Quiescent: true, Head: string(head), ArtifactID: ar.ID,
		DeliveryOutcome: &domain.DeliveryOutcomeReport{Outcome: "partial", DiagnosticCode: "environment_unready", ProcessState: "stopped", ProcessExitCode: &zero, ChangedFiles: &changed, ArtifactState: "uploaded", RemainingItems: []string{"finish tests"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if mode == "legacy" || mode == "wrong-candidate" {
		if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
			var task domain.Task
			var run domain.Run
			var history domain.DeliveryOutcomeStatus
			if e := tx.Get("task", repair.Task.ID, &task); e != nil {
				return e
			}
			if e := tx.Get("run", repair.Run.ID, &run); e != nil {
				return e
			}
			if e := tx.Get("delivery_outcome_history", repair.Run.ID, &history); e != nil {
				return e
			}
			if mode == "legacy" {
				run.DeliveryMain = ""
				history.FrozenMain = ""
				task.DeliveryOutcome.FrozenMain = ""
			} else {
				run.CandidateID = "unrelated-candidate"
			}
			if e := tx.Put("task", task.ID, task); e != nil {
				return e
			}
			if e := tx.Put("run", run.ID, run); e != nil {
				return e
			}
			return tx.Put("delivery_outcome_history", run.ID, history)
		}); err != nil {
			t.Fatal(err)
		}
	}
	task := f.snapshot(t).Tasks[0]
	if mode == "wrong-candidate" {
		if task.DeliveryOutcome.CanResume {
			t.Fatal("wrong provenance advertised as ready")
		}
		return
	}
	if task.DeliveryOutcome == nil || !task.DeliveryOutcome.Holding || !task.DeliveryOutcome.CanResume {
		t.Fatal("expected locally eligible continuation", task)
	}
	main, err := f.w.Base(ctx)
	if err != nil || main != prior.Main {
		t.Fatal("fixture main changed", main, err)
	}
	in := domain.DeliveryResumeRequest{ExpectedVersion: task.Version, SourceRunID: repair.Run.ID, ExpectedHead: string(head), Reason: "Owner verified original host and requests exact partial snapshot"}
	if mode == "main-changed" || mode == "after-preview" || mode == "after-grant" {
		if mode != "main-changed" {
			raw, err := f.w.PreviewDeliveryResume(ctx, f.owner, task.ID, in)
			preview := itDecode[domain.DeliveryResumePreview](t, raw, err)
			if preview.FrozenMain != prior.Main {
				t.Fatal("green preview had wrong main", preview)
			}
		}
		if mode == "after-grant" {
			raw, err := f.w.ResumeDelivery(ctx, f.owner, "granted-before-drift", task.ID, in)
			granted := itDecode[domain.Task](t, raw, err)
			if !granted.DeliveryOutcome.ResumeAuthorized {
				t.Fatal("grant not issued", granted)
			}
		}

		other := filepath.Join(t.TempDir(), "other")
		if err = f.g.Clone(ctx, f.remote, other); err != nil {
			t.Fatal(err)
		}
		if err = f.g.Checkout(ctx, other, f.b); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(other, "src", "other.txt"), []byte("separate remote change"), 0600); err != nil {
			t.Fatal(err)
		}
		later, err := f.g.CommitAll(ctx, other, "separate change", gitops.Identity{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.g.Publish(ctx, other, f.remote, "refs/heads/main", f.b, later); err != nil {
			t.Fatal(err)
		}
		if mode == "after-grant" {
			req := domain.ClaimRequest{AssignmentContextVersion: domain.AssignmentContextVersion, ReviewContractVersion: domain.ReviewContractVersion, FixedHandoffVersion: domain.FixedHandoffVersion, DeliveryOutcomeVersion: domain.DeliveryOutcomeContractVersion, Capabilities: recoveryCapabilities("codex")}
			raw, err := f.w.Claim(ctx, f.node, "claim-after-main-drift", req)
			got := itDecode[*domain.Assignment](t, raw, err)
			if got != nil {
				t.Fatal("old grant acquired after remote drift", got)
			}
			after := f.snapshot(t).Tasks[0]
			t.Logf("visible: state=%s hold=%q reason=%q resume=%v", after.State, after.HoldReason, after.DeliveryOutcome.Reason, after.DeliveryOutcome.ResumeAuthorized)
			if after.DeliveryOutcome.Head != string(head) || after.CurrentRunID != "" {
				t.Fatal("held material lost", after)
			}
			if after.DeliveryOutcome.ResumeAuthorized || after.HoldReason == "" || !strings.Contains(after.DeliveryOutcome.Reason, "授权后发现当前主干已变化") || after.Generation != task.Generation || after.Repairs != task.Repairs {
				t.Fatal("stale grant still advertised as approved/ready", after)
			}
			return
		}
		if _, err = f.w.PreviewDeliveryResume(ctx, f.owner, task.ID, in); err == nil {
			t.Fatal("preview accepted moved main")
		}
		if _, err = f.w.ResumeDelivery(ctx, f.owner, "resume-changed", task.ID, in); err == nil {
			t.Fatal("changed main was accepted")
		}
		after := f.snapshot(t).Tasks[0]
		if after.Version != task.Version || after.DeliveryOutcome.ResumeAuthorized || after.DeliveryOutcome.Head != string(head) || after.CurrentRunID != "" {
			t.Fatal("rejected confirmation mutated task", after)
		}
		return
	}
	previewRaw, err := f.w.PreviewDeliveryResume(ctx, f.owner, task.ID, in)
	preview := itDecode[domain.DeliveryResumePreview](t, previewRaw, err)
	if preview.FrozenMain != prior.Main || preview.WorkInput != prior.Commit || preview.Head != string(head) || preview.SourceRunID != repair.Run.ID || preview.OriginalNodeID != repair.Run.NodeID || preview.TaskVersion != task.Version {
		t.Fatal("preview did not distinguish frozen main, input and head", preview)
	}
	unchanged := f.snapshot(t).Tasks[0]
	if unchanged.Version != task.Version || unchanged.DeliveryOutcome.ResumeAuthorized || unchanged.CurrentRunID != "" {
		t.Fatal("preview is not read-only", unchanged)
	}
	raw, err := f.w.ResumeDelivery(ctx, f.owner, "resume-unlanded-repair", task.ID, in)
	next := itDecode[domain.Task](t, raw, err)
	if !next.DeliveryOutcome.ResumeAuthorized || next.DeliveryOutcome.ResumeMain != prior.Main || next.DeliveryOutcome.Head != string(head) || next.Repairs != task.Repairs {
		t.Fatal("resume did not preserve original main, fixed snapshot and allowance", next)
	}
	raw2, err := f.w.ResumeDelivery(ctx, f.owner, "resume-unlanded-repair", task.ID, in)
	if err != nil || string(raw) != string(raw2) {
		t.Fatal("idempotent resume lost", err)
	}
	resumed := deliveryFixtureClaim(t, f, "claim-unlanded-resume")
	if resumed.Run.Base != string(head) || resumed.Run.NodeID != repair.Run.NodeID || resumed.Run.Generation != repair.Run.Generation+1 || resumed.Run.DeliveryBase != prior.Main {
		t.Fatal("continuation did not preserve cumulative task baseline", resumed)
	}
	end, artifact := deliveryFixtureArtifact(t, f, resumed, "repair-final.txt")
	raw, err = f.s.Complete(ctx, f.node, "complete-resumed", resumed.Run.ID, domain.CompleteRequest{
		Generation: resumed.Run.Generation, Status: "succeeded", Quiescent: true, Head: string(end), ArtifactID: artifact.ID,
		DeliveryOutcome: &domain.DeliveryOutcomeReport{Outcome: "delivered", DiagnosticCode: "agent_reported_delivered", ProcessState: "stopped", ProcessExitCode: &zero, ChangedFiles: &changed, RemainingItems: []string{}},
	})
	run := itDecode[domain.Run](t, raw, err)
	var fixed domain.Candidate
	for _, c := range f.snapshot(t).Candidates {
		if c.SourceRunID == run.ID {
			fixed = c
		}
	}
	if fixed.Base != prior.Main || fixed.Head != string(end) {
		t.Fatal("candidate cumulative baseline lost", fixed)
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		if !candidateSourceBaseMatches(tx, run, fixed) {
			t.Fatal("candidate provenance rejected after original-node continuation")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if actual, err := f.g.Query(ctx, f.remote, "refs/heads/main"); err != nil || actual != f.b {
		t.Fatal("unexpected merge", actual, err)
	}
}
