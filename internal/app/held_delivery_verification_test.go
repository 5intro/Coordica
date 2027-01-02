package app

import (
	"context"
	"os"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestHeldDeliveryVerificationExactAcceptedSnapshot(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(map[bool]string{false: "passes", true: "fails"}[failure], func(t *testing.T) {
			ctx := context.Background()
			f := newITFixture(t)
			source := deliveryFixtureClaim(t, f, "source")
			head, ar := deliveryFixtureArtifact(t, f, source, "partial.txt")
			zero, changed := 0, 1
			_, err := f.s.Complete(ctx, f.node, "hold", source.Run.ID, domain.CompleteRequest{Generation: source.Run.Generation, Status: "succeeded", Quiescent: true, Head: string(head), ArtifactID: ar.ID, DeliveryOutcome: &domain.DeliveryOutcomeReport{Outcome: "partial", DiagnosticCode: "environment_unready", ProcessState: "stopped", ProcessExitCode: &zero, ChangedFiles: &changed, RemainingItems: []string{"tests"}}})
			if err != nil {
				t.Fatal(err)
			}
			task := f.snapshot(t).Tasks[0]
			arg := "src/partial.txt"
			if failure {
				arg = "src/nonexistent.txt"
			}
			raw, err := f.s.SaveTestSuite(ctx, f.owner, "suite", domain.TestSuiteSave{Suite: domain.TestSuite{ID: "fixed", Name: "fixed snapshot", Enabled: true, Stage: "project", Checks: []domain.Check{{Name: "require-file", Command: "git", Args: []string{"cat-file", "-e", "HEAD:" + arg}, TimeoutSeconds: 10}}}})
			suite := itDecode[domain.TestSuite](t, raw, err)
			if !failure {
				if err = os.Rename(f.remote, f.remote+".offline"); err != nil {
					t.Fatal(err)
				}
				if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
					var n domain.Node
					if e := tx.Get("node", source.Run.NodeID, &n); e != nil {
						return e
					}
					n.LastSeen = f.s.Now().Add(-time.Hour)
					return tx.Put("node", n.ID, n)
				}); err != nil {
					t.Fatal(err)
				}
			}
			in := domain.HeldDeliveryVerificationRequest{ExpectedVersion: task.Version, SourceRunID: source.Run.ID, ExpectedHead: string(head), SuiteID: suite.ID, SuiteVersion: suite.Version, BudgetSeconds: 60, MaxRunSeconds: 30}
			if _, err = f.w.StartHeldDeliveryVerification(ctx, f.node, "forbidden", task.ID, in); err == nil {
				t.Fatal("node authorized verification")
			}
			raw, err = f.w.StartHeldDeliveryVerification(ctx, f.owner, "verify", task.ID, in)
			vt := itDecode[domain.Task](t, raw, err)
			if vt.Verification == nil || vt.Verification.HeldDelivery == nil || vt.Verification.Commit != string(head) || vt.Verification.HeldDelivery.ArtifactID != ar.ID || vt.Verification.HeldDelivery.TaskID != task.ID || vt.MaxRetries != 0 {
				t.Fatal("fixed material not bound", vt)
			}
			replay, err := f.w.StartHeldDeliveryVerification(ctx, f.owner, "verify", task.ID, in)
			if err != nil || string(replay) != string(raw) {
				t.Fatal("lost response replay", err)
			}
			if _, err = f.w.StartHeldDeliveryVerification(ctx, f.owner, "duplicate", task.ID, in); err == nil {
				t.Fatal("duplicate scheduled")
			}
			if _, err = f.w.ResumeDelivery(ctx, f.owner, "while-verifying", task.ID, domain.DeliveryResumeRequest{ExpectedVersion: task.Version, SourceRunID: source.Run.ID, ExpectedHead: string(head), Reason: "do not race tests"}); err == nil {
				t.Fatal("resume while verification pending")
			}
			worker := VerificationWorker{Integration: f.w}
			if err = worker.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			state := f.snapshot(t)
			for _, v := range state.Tasks {
				if v.ID == task.ID && (v.Version != task.Version || !v.DeliveryOutcome.Holding || v.CurrentRunID != "") {
					t.Fatal("verification changed original task", v)
				}
				if v.ID == vt.ID && ((failure && v.HoldReason != "tests_failed") || (!failure && v.State != "verified")) {
					t.Fatal("verification state incorrect", v)
				}
			}
			count := 0
			for _, r := range state.Runs {
				if r.TaskID == vt.ID {
					count++
					if r.Kind != "verification" || r.Base != string(head) || r.TestReport == nil || !r.Quiescent || len(r.TestReport.Checks) != 1 || r.TestReport.Checks[0].Passed == failure {
						t.Fatal("invalid independent evidence", r)
					}
				}
			}
			if count != 1 || len(state.Candidates) != 0 {
				t.Fatal("duplicated execution or new code candidate", state)
			}
		})
	}
}
