package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func TestDeliveryRevisedAcceptancePreservesFrozenMainAndInput(t *testing.T) {
	for _, mode := range []string{"valid", "verified-snapshot", "second-revision", "missing-revision", "wrong-auth", "missing-review", "missing-source-stop", "wrong-input", "wrong-artifact", "legacy", "main-changed", "wrong-parent", "damaged-bundle", "restore-evidence"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			f, task, prior, review := blockedAcceptanceFixture(t)
			revise := func(key string, task domain.Task, prior domain.Candidate) domain.Task {
				in := acceptanceRevisionRequest(task, prior)
				in.Acceptance += key
				raw, err := ReviseTaskAcceptance(ctx, f.s, f.owner, key, task.ID, in)
				out := itDecode[domain.Task](t, raw, err)
				_, err = f.s.TaskAction(ctx, f.owner, key+"-resume", out.ID, "resume", domain.VersionRequest{ExpectedVersion: out.Version})
				if err != nil {
					t.Fatal(err)
				}
				return out
			}
			revised := revise("acceptance-1", task, prior)
			if mode == "second-revision" {
				repaired := f.claim(t, "implement")
				finishAcceptanceRepair(t, f, repaired, prior)
				// finishAcceptanceRepair holds the fresh review Run.
				snap := f.snapshot(t)
				current := snap.Tasks[0]
				var fresh domain.Run
				for _, run := range snap.Runs {
					if run.ID == current.CurrentRunID {
						fresh = run
					}
				}
				for _, c := range snap.Candidates {
					if c.ID == current.CurrentCandidateID {
						prior = c
					}
				}
				assignment := domain.Assignment{Run: fresh, Candidate: &prior}
				_, err := f.s.Complete(ctx, f.node, "second-block", fresh.ID, domain.CompleteRequest{Generation: fresh.Generation, Status: "succeeded", Quiescent: true, Review: testReview(assignment, domain.Review{Candidate: prior.Commit, Verdict: "blocked", Summary: "still needs repair", Findings: []string{"new acceptance mismatch"}})})
				if err != nil {
					t.Fatal(err)
				}
				task = f.snapshot(t).Tasks[0]
				revised = revise("acceptance-2", task, prior)
				review = assignment
			}
			repair := deliveryFixtureClaim(t, f, "revised-claim")
			if repair.Run.Base != prior.Commit || repair.Run.DeliveryMain != prior.Main || repair.Run.AuthorizationVersion != revised.AuthorizationVersion {
				t.Fatal("not exact revised source", repair.Run)
			}
			var head gitops.OID
			var ar domain.Artifact
			if mode == "wrong-parent" {
				head, ar = revisedWrongParentArtifact(t, f, repair)
			} else {
				head, ar = deliveryFixtureArtifact(t, f, repair, "revised-partial.txt")
			}
			zero, changed := 0, 1
			_, err := f.s.Complete(ctx, f.node, "revised-hold", repair.Run.ID, domain.CompleteRequest{Generation: repair.Run.Generation, Status: "succeeded", Quiescent: true, Head: string(head), ArtifactID: ar.ID, DeliveryOutcome: &domain.DeliveryOutcomeReport{Outcome: "partial", DiagnosticCode: "environment_unready", ProcessState: "stopped", ProcessExitCode: &zero, ChangedFiles: &changed, ArtifactState: "uploaded", RemainingItems: []string{"tests"}}})
			if err != nil {
				t.Fatal(err)
			}
			var savedRevision taskAcceptanceRevision
			if mode != "valid" && mode != "second-revision" {
				if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
					switch mode {
					case "missing-revision", "restore-evidence":
						key := task.ID + "_" + strconv.FormatInt(revised.AuthorizationVersion, 10)
						if err := tx.Get("task_acceptance_revision", key, &savedRevision); err != nil {
							return err
						}
						return tx.Delete("task_acceptance_revision", key)
					case "wrong-auth":
						var revision taskAcceptanceRevision
						id := task.ID + "_" + strconv.FormatInt(revised.AuthorizationVersion, 10)
						if err := tx.Get("task_acceptance_revision", id, &revision); err != nil {
							return err
						}
						revision.Before.AuthorizationVersion--
						return tx.Put("task_acceptance_revision", id, revision)
					case "missing-review":
						return tx.Delete("review_receipt", review.Run.ID)
					case "missing-source-stop":
						var previous domain.Run
						if err := tx.Get("run", prior.SourceRunID, &previous); err != nil {
							return err
						}
						previous.Quiescent = false
						return tx.Put("run", previous.ID, previous)
					case "wrong-input":
						var run domain.Run
						if err := tx.Get("run", repair.Run.ID, &run); err != nil {
							return err
						}
						run.Base = strings.Repeat("d", 40)
						return tx.Put("run", run.ID, run)
					case "wrong-artifact":
						ar.SHA256 = strings.Repeat("a", 64)
						return tx.Put("artifact", ar.ID, ar)
					case "legacy":
						var r domain.Run
						var h domain.DeliveryOutcomeStatus
						var t domain.Task
						if err := tx.Get("run", repair.Run.ID, &r); err != nil {
							return err
						}
						if err := tx.Get("delivery_outcome_history", r.ID, &h); err != nil {
							return err
						}
						if err := tx.Get("task", task.ID, &t); err != nil {
							return err
						}
						r.DeliveryMain = ""
						h.FrozenMain = ""
						t.DeliveryOutcome.FrozenMain = ""
						if err := tx.Put("run", r.ID, r); err != nil {
							return err
						}
						if err := tx.Put("delivery_outcome_history", r.ID, h); err != nil {
							return err
						}
						return tx.Put("task", t.ID, t)
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			task = f.snapshot(t).Tasks[0]
			in := domain.DeliveryResumeRequest{ExpectedVersion: task.Version, SourceRunID: repair.Run.ID, ExpectedHead: string(head), Reason: "Keep fixed input and original node"}
			if mode == "main-changed" {
				advanceRevisionMain(t, f)
			}
			if mode == "damaged-bundle" {
				path := filepath.Join(f.s.Dir, "artifacts", ar.ID)
				if err = os.WriteFile(path, []byte("damaged synthetic bundle"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "main-changed" || mode == "wrong-parent" || mode == "damaged-bundle" {
				// Metadata is locally admissible; the real Git preview must
				// still validate current main, actual parent lineage and bytes.
				if !task.DeliveryOutcome.CanResume {
					t.Fatal("local source should be eligible")
				}
				_, err = f.w.PreviewDeliveryResume(ctx, f.owner, task.ID, in)
				want := map[string]string{"main-changed": "当前主干", "wrong-parent": "原工作输入", "damaged-bundle": "内容摘要"}[mode]
				var failure *domain.Error
				if !errors.As(err, &failure) || failure.Code != "candidate_changed" || !strings.Contains(failure.Message, want) {
					t.Fatal("wrong actual material diagnostic", err)
				}
				if got := f.snapshot(t).Tasks[0]; got.Version != task.Version || got.DeliveryOutcome.Head != string(head) || got.DeliveryOutcome.ResumeAuthorized {
					t.Fatal("failed material validation altered task")
				}
				return
			}
			if mode == "restore-evidence" {
				if task.DeliveryOutcome.CanResume || task.DeliveryOutcome.CanVerify || !strings.Contains(task.DeliveryOutcome.Reason, "不可变验收修订") {
					t.Fatal("missing evidence not explicit", task.DeliveryOutcome)
				}
				// Simulate restoration of the exact genuine pre-existing receipt.
				if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
					return tx.Put("task_acceptance_revision", task.ID+"_"+strconv.FormatInt(revised.AuthorizationVersion, 10), savedRevision)
				}); err != nil {
					t.Fatal(err)
				}
				task = f.snapshot(t).Tasks[0]
			}
			if mode != "valid" && mode != "verified-snapshot" && mode != "second-revision" && mode != "legacy" && mode != "restore-evidence" {
				if task.DeliveryOutcome.CanResume || task.DeliveryOutcome.CanVerify {
					t.Fatal("invalid provenance advertised", task.DeliveryOutcome)
				}
				if _, err = f.w.ResumeDelivery(ctx, f.owner, "bad-resume", task.ID, in); err == nil {
					t.Fatal("invalid provenance allowed")
				}
				if got := f.snapshot(t).Tasks[0]; got.Version != task.Version || got.Generation != task.Generation || got.DeliveryOutcome.Head != string(head) {
					t.Fatal("rejected request changed task")
				}
				return
			}
			if !task.DeliveryOutcome.CanResume || !task.DeliveryOutcome.CanVerify {
				t.Fatal("legitimate revised fixed input blocked", task.DeliveryOutcome.Reason)
			}
			raw, err := f.w.PreviewDeliveryResume(ctx, f.owner, task.ID, in)
			preview := itDecode[domain.DeliveryResumePreview](t, raw, err)
			if preview.FrozenMain != prior.Main || preview.WorkInput != prior.Commit || preview.Head != string(head) {
				t.Fatal("wrong M/C/H", preview)
			}
			if mode == "verified-snapshot" {
				raw, err = f.s.SaveTestSuite(ctx, f.owner, "revision-suite", domain.TestSuiteSave{Suite: domain.TestSuite{ID: "revised_snapshot", Name: "revised input", Enabled: true, Stage: "project", Checks: []domain.Check{{Name: "old-and-new", Command: "git", Args: []string{"cat-file", "-e", "HEAD:src/revised-partial.txt"}, TimeoutSeconds: 10}}}})
				suite := itDecode[domain.TestSuite](t, raw, err)
				req := domain.HeldDeliveryVerificationRequest{ExpectedVersion: task.Version, SourceRunID: repair.Run.ID, ExpectedHead: string(head), SuiteID: suite.ID, SuiteVersion: suite.Version, BudgetSeconds: 60, MaxRunSeconds: 30}
				raw, err = f.w.StartHeldDeliveryVerification(ctx, f.owner, "verify-revised", task.ID, req)
				verify := itDecode[domain.Task](t, raw, err)
				if verify.Verification.HeldDelivery.FrozenMain != prior.Main || verify.Verification.HeldDelivery.WorkInput != prior.Commit || verify.Verification.Commit != string(head) {
					t.Fatal("verification lost M/C/H")
				}
				worker := VerificationWorker{Integration: f.w}
				if err = worker.Tick(ctx); err != nil {
					t.Fatal(err)
				}
				for _, v := range f.snapshot(t).Tasks {
					if v.ID == verify.ID && v.State != "verified" {
						t.Fatal("actual fixed snapshot was not verified", v)
					}
					if v.ID == task.ID && (v.Version != task.Version || !v.DeliveryOutcome.Holding || v.CurrentRunID != "") {
						t.Fatal("independent verification changed original task", v)
					}
				}
			}
			raw, err = f.w.ResumeDelivery(ctx, f.owner, "good-resume", task.ID, in)
			next := itDecode[domain.Task](t, raw, err)
			if !next.DeliveryOutcome.ResumeAuthorized || next.Repairs != task.Repairs {
				t.Fatal("bad grant", next)
			}
			resumed := deliveryFixtureClaim(t, f, "claim-resume")
			if resumed.Run.Base != string(head) || resumed.Run.DeliveryBase != prior.Main || resumed.Run.NodeID != repair.Run.NodeID {
				t.Fatal("wrong continuation", resumed.Run)
			}
			end, artifact := deliveryFixtureArtifact(t, f, resumed, "revised-final.txt")
			raw, err = f.s.Complete(ctx, f.node, "finish-revised-resume", resumed.Run.ID, domain.CompleteRequest{Generation: resumed.Run.Generation, Status: "succeeded", Quiescent: true, Head: string(end), ArtifactID: artifact.ID, DeliveryOutcome: &domain.DeliveryOutcomeReport{Outcome: "delivered", DiagnosticCode: "agent_reported_delivered", ProcessState: "stopped", ProcessExitCode: &zero, ChangedFiles: &changed, ArtifactState: "uploaded"}})
			finished := itDecode[domain.Run](t, raw, err)
			snap := f.snapshot(t)
			for _, c := range snap.Candidates {
				if c.SourceRunID == finished.ID {
					if c.Base != prior.Main {
						t.Fatal("lost M")
					}
					if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
						if !candidateSourceBaseMatches(tx, finished, c) {
							t.Fatal("final candidate proof failed")
						}
						return nil
					}); err != nil {
						t.Fatal(err)
					}
					return
				}
			}
			t.Fatal("candidate not created")
		})
	}
}

// A synthetic sibling of C shares M, but is not based on the exact issued C.
func revisedWrongParentArtifact(t *testing.T, f *itFixture, repair domain.Assignment) (gitops.OID, domain.Artifact) {
	t.Helper()
	ctx := context.Background()
	work := filepath.Join(t.TempDir(), "wrong-parent")
	if err := f.g.Clone(ctx, f.remote, work); err != nil {
		t.Fatal(err)
	}
	if err := f.g.Checkout(ctx, work, f.b); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "src", "different-input.txt"), []byte("sibling of C"), 0600); err != nil {
		t.Fatal(err)
	}
	head, err := f.g.CommitAll(ctx, work, "different work input", gitops.Identity{})
	if err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "wrong-parent.bundle")
	if _, err = f.g.CreateBundle(ctx, work, f.b, head, bundle); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(bundle)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	ar, err := f.s.UploadArtifact(ctx, f.node, repair.Run.ID, file)
	if err != nil {
		t.Fatal(err)
	}
	return head, ar
}

func advanceRevisionMain(t *testing.T, f *itFixture) {
	t.Helper()
	ctx := context.Background()
	work := filepath.Join(t.TempDir(), "main-drift")
	if err := f.g.Clone(ctx, f.remote, work); err != nil {
		t.Fatal(err)
	}
	if err := f.g.Checkout(ctx, work, f.b); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "src", "remote-change.txt"), []byte("independent main change"), 0600); err != nil {
		t.Fatal(err)
	}
	head, err := f.g.CommitAll(ctx, work, "remote change", gitops.Identity{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.g.Publish(ctx, work, f.remote, "refs/heads/main", f.b, head); err != nil {
		t.Fatal(err)
	}
}

func TestRevisedAcceptancePreparationRechecksExactWorkInput(t *testing.T) {
	for _, mode := range []string{"valid", "wrong-parent", "missing-receipt"} {
		t.Run(mode, func(t *testing.T) {
			f, task, old, _ := blockedAcceptanceFixture(t)
			ctx := context.Background()
			raw, err := ReviseTaskAcceptance(ctx, f.s, f.owner, "revise-direct", task.ID, acceptanceRevisionRequest(task, old))
			revised := itDecode[domain.Task](t, raw, err)
			if _, err = f.s.TaskAction(ctx, f.owner, "resume-direct", task.ID, "resume", domain.VersionRequest{ExpectedVersion: revised.Version}); err != nil {
				t.Fatal(err)
			}
			repair := deliveryFixtureClaim(t, f, "claim-direct")
			var h gitops.OID
			var ar domain.Artifact
			if mode == "wrong-parent" {
				h, ar = revisedWrongParentArtifact(t, f, repair)
			} else {
				h, ar = deliveryFixtureArtifact(t, f, repair, "direct-revision.txt")
			}
			zero, changed := 0, 1
			raw, err = f.s.Complete(ctx, f.node, "complete-direct", repair.Run.ID, domain.CompleteRequest{Generation: repair.Run.Generation, Status: "succeeded", Quiescent: true, Head: string(h), ArtifactID: ar.ID, DeliveryOutcome: &domain.DeliveryOutcomeReport{Outcome: "delivered", DiagnosticCode: "agent_reported_delivered", ProcessState: "stopped", ProcessExitCode: &zero, ChangedFiles: &changed, ArtifactState: "uploaded"}})
			run := itDecode[domain.Run](t, raw, err)
			snap := f.snapshot(t)
			task = snap.Tasks[0]
			var c domain.Candidate
			for _, candidate := range snap.Candidates {
				if candidate.ID == task.CurrentCandidateID {
					c = candidate
				}
			}
			if c.State != "accepted" || c.Base != old.Main || c.SourceRunID != run.ID {
				t.Fatal(c)
			}
			if mode == "missing-receipt" {
				var oldReceipt domain.Review
				if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
					if e := tx.Get("review_receipt", old.Review.RunID, &oldReceipt); e != nil {
						return e
					}
					return tx.Delete("review_receipt", old.Review.RunID)
				}); err != nil {
					t.Fatal(err)
				}
				if err = f.w.Tick(ctx); err != nil {
					t.Fatal(err)
				}
				snap = f.snapshot(t)
				task = snap.Tasks[0]
				for _, candidate := range snap.Candidates {
					if candidate.ID == task.CurrentCandidateID {
						c = candidate
					}
				}
				if c.State != "rejected" || !strings.Contains(c.Detail, "原审查回执") {
					t.Fatal("missing evidence not isolated", c)
				}
				if err = f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("review_receipt", old.Review.RunID, oldReceipt) }); err != nil {
					t.Fatal(err)
				}
				raw, err = f.s.TaskAction(ctx, f.owner, "retry-after-evidence", task.ID, "retry-integration", domain.VersionRequest{ExpectedVersion: task.Version})
				if err != nil {
					t.Fatal(err)
				}
				_ = raw
			}
			if err = f.w.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			snap = f.snapshot(t)
			task = snap.Tasks[0]
			for _, candidate := range snap.Candidates {
				if candidate.ID == task.CurrentCandidateID {
					c = candidate
				}
			}
			if mode == "wrong-parent" {
				if c.State != "rejected" || !strings.Contains(c.Detail, "原工作输入") {
					t.Fatal("wrong input was prepared", c)
				}
				return
			}
			if c.State != "prechecking" || c.SourceRunID != run.ID || c.Base != old.Main {
				t.Fatal("valid material did not resume verification", c)
			}
		})
	}
}

func TestRevisedAcceptanceClaimKeepsOriginalDeveloper(t *testing.T) {
	f, task, old, _ := blockedAcceptanceFixture(t)
	ctx := context.Background()
	raw, err := ReviseTaskAcceptance(ctx, f.s, f.owner, "revise-claim", task.ID, acceptanceRevisionRequest(task, old))
	revised := itDecode[domain.Task](t, raw, err)
	if _, err = f.s.TaskAction(ctx, f.owner, "resume-revised-claim", task.ID, "resume", domain.VersionRequest{ExpectedVersion: revised.Version}); err != nil {
		t.Fatal(err)
	}
	raw, err = f.s.CreatePairing(ctx, f.owner, "pair-other", "Another node")
	pairing := itDecode[map[string]string](t, raw, err)
	registration, err := f.s.Register(ctx, domain.RegisterRequest{Code: pairing["code"], Name: "Another node", Platform: "test", Capacity: 1})
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.s.Authenticate(ctx, registration.Token)
	if err != nil {
		t.Fatal(err)
	}
	req := domain.ClaimRequest{AssignmentContextVersion: domain.AssignmentContextVersion, ReviewContractVersion: domain.ReviewContractVersion, FixedHandoffVersion: domain.FixedHandoffVersion, DeliveryOutcomeVersion: domain.DeliveryOutcomeContractVersion, Capabilities: recoveryCapabilities("codex")}
	if err = f.s.ReportNodePresence(ctx, other, req); err != nil {
		t.Fatal(err)
	}
	base, err := f.w.Base(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = f.s.Claim(ctx, other, "wrong-original-node", req, base)
	if got := itDecode[*domain.Assignment](t, raw, err); got != nil {
		t.Fatal("other node stole original revised input", got)
	}
	task = f.snapshot(t).Tasks[0]
	if task.HoldReason != "" || task.CurrentRunID != "" {
		t.Fatal("other node globally held task", task)
	}
	repair := deliveryFixtureClaim(t, f, "right-original-node")
	if repair.Run.NodeID != f.node.NodeID || repair.Run.Base != old.Commit {
		t.Fatal("original node lost revised material", repair.Run)
	}
}
