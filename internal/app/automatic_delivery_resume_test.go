package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
	"os"
	"path/filepath"
	"testing"
)

func TestAutomaticHeldDeliveryRecoveryOnlyOnceFromOriginalSnapshot(t *testing.T) {
	for _, tc := range []string{"prelaunch", "accepted snapshot", "manual pause", "project disabled", "missing stop", "main drift", "formal failure without proof"} {
		t.Run(tc, func(t *testing.T) {
			ctx := context.Background()
			f := newITFixture(t)
			t0 := f.snapshot(t).Tasks[0]
			raw, err := f.s.BindTaskRouting(ctx, f.owner, "bind-auto-held", t0.ID, domain.TaskRoutingRequest{ExpectedVersion: t0.Version, DevelopmentNodeID: f.node.NodeID, Reason: "original Windows host"})
			_ = itDecode[domain.Task](t, raw, err)
			if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
				var n domain.Node
				if e := tx.Get("node", f.node.NodeID, &n); e != nil {
					return e
				}
				n.Platform = "windows/amd64"
				if e := tx.Put("node", n.ID, n); e != nil {
					return e
				}
				s, e := automation(tx)
				if e != nil {
					return e
				}
				s.Enabled = true
				return tx.Put("automation", "current", s)
			}); err != nil {
				t.Fatal(err)
			}
			ready := domain.ClaimRequest{AssignmentContextVersion: domain.AssignmentContextVersion, ReviewContractVersion: domain.ReviewContractVersion, FixedHandoffVersion: domain.FixedHandoffVersion, DeliveryOutcomeVersion: domain.DeliveryOutcomeContractVersion, Capabilities: recoveryCapabilities("codex"), ExecutionPreflightVersion: 1, ExecutionPreflights: []domain.ExecutionPreflightReceipt{{Tool: "codex", Role: "implement", Code: "ready", Ready: true}}}
			claim := func(key string) *domain.Assignment {
				t.Helper()
				if e := f.s.ReportNodePresence(ctx, f.node, ready); e != nil {
					t.Fatal(e)
				}
				main, e := f.w.Base(ctx)
				if e != nil {
					t.Fatal(e)
				}
				b, e := f.s.Claim(ctx, f.node, key, ready, main)
				return itDecode[*domain.Assignment](t, b, e)
			}
			first := claim("first")
			if first == nil {
				t.Fatal("no first run")
			}
			outcome := &domain.DeliveryOutcomeReport{Outcome: "blocked", DiagnosticCode: "windows_execution_unready", ProcessState: "not_started"}
			complete := domain.CompleteRequest{Generation: first.Run.Generation, Status: domain.CompletionTerminalFailure, Quiescent: tc != "missing stop", ExecutionFailureCode: "environment_unready", DeliveryOutcome: outcome}
			if tc == "formal failure without proof" {
				complete.ExecutionFailureCode = "environment_unready"
				outcome.DiagnosticCode = "windows_helper_init_failed"
			}
			expected := first.Run.Base
			if tc == "accepted snapshot" {
				head, ar := deliveryFixtureArtifact(t, f, *first, "auto-continued.txt")
				expected = string(head)
				complete.Head = expected
				complete.ArtifactID = ar.ID
				outcome.ProcessState = "stopped"
				outcome.Outcome = "partial"
				outcome.ArtifactState = "uploaded"
			}
			if _, err = f.s.Complete(ctx, f.node, "first-failed", first.Run.ID, complete); err != nil {
				t.Fatal(err)
			}
			held := f.snapshot(t).Tasks[0]
			if tc == "manual pause" || tc == "project disabled" {
				if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
					if tc == "manual pause" {
						var a domain.Task
						if e := tx.Get("task", held.ID, &a); e != nil {
							return e
						}
						a.HoldReason = "paused"
						a.Version++
						return tx.Put("task", a.ID, a)
					}
					s, e := automation(tx)
					if e != nil {
						return e
					}
					s.Enabled = false
					return tx.Put("automation", "current", s)
				}); err != nil {
					t.Fatal(err)
				}
			}
			// The false -> pending -> fresh receipt sequence retires the stale
			// positive evidence invalidated by the actual failed launch.
			pending := ready
			pending.ExecutionPreflights = nil
			if err = f.s.ReportNodePresence(ctx, f.node, pending); err != nil {
				t.Fatal(err)
			}
			if err = f.s.ReportNodePresence(ctx, f.node, ready); err != nil {
				t.Fatal(err)
			}
			if tc == "main drift" {
				work := filepath.Join(t.TempDir(), "other")
				if err = f.g.Clone(ctx, f.remote, work); err != nil {
					t.Fatal(err)
				}
				if err = f.g.Checkout(ctx, work, f.b); err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(filepath.Join(work, "src", "outside.txt"), []byte("remote drift"), 0600); err != nil {
					t.Fatal(err)
				}
				later, e := f.g.CommitAll(ctx, work, "new synthetic main", gitops.Identity{})
				if e != nil {
					t.Fatal(e)
				}
				if _, e = f.g.Publish(ctx, work, f.remote, "refs/heads/main", f.b, later); e != nil {
					t.Fatal(e)
				}
			}
			if err = f.w.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			result := f.snapshot(t)
			task := result.Tasks[0]
			if tc != "prelaunch" && tc != "accepted snapshot" {
				if task.DeliveryOutcome == nil || task.DeliveryOutcome.ResumeAuthorized || len(result.Runs) != 1 {
					t.Fatal("unsafe grant", task)
				}
				return
			}
			if task.DeliveryOutcome == nil || !task.DeliveryOutcome.ResumeAuthorized || task.DeliveryOutcome.Head != expected || task.DeliveryOutcome.ResumeDigest == "" || task.Repairs != held.Repairs || task.Retries != held.Retries || len(result.Runs) != 1 {
				_ = f.s.DB.View(ctx, func(tx *store.Tx) error {
					p, _ := getProject(tx)
					r, e := deliveryResumeGate(tx, p, task, f.s.Now())
					t.Logf("source gate: %v %+v outcome=%+v", e, r, *task.DeliveryOutcome)
					t.Log("automatic gate", automaticHeldDeliveryGate(tx, p, task, r, f.s.Now()))
					var mark automaticDeliveryResumeRecord
					t.Log("marker", tx.Get("automatic_delivery_resume", task.ID, &mark), mark)
					return nil
				})
				t.Fatalf("not a fixed auto grant: %+v", task)
			}
			if err = f.w.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			if !f.snapshot(t).Tasks[0].DeliveryOutcome.ResumeAuthorized {
				t.Fatal("repeated tick destroyed grant")
			}
			resumed := claim("continued")
			if resumed == nil || resumed.Run.Base != expected || resumed.Run.NodeID != first.Run.NodeID || resumed.Run.Generation != first.Run.Generation+1 {
				t.Fatal("wrong continuation", resumed)
			}
			// Second actual failure, same approval. Even a fresh diagnostic cannot
			// create an endless sequence of automatically granted resumes.
			if _, err = f.s.Complete(ctx, f.node, "second-failed", resumed.Run.ID, domain.CompleteRequest{Generation: resumed.Run.Generation, Status: domain.CompletionTerminalFailure, Quiescent: true, ExecutionFailureCode: "environment_unready", DeliveryOutcome: &domain.DeliveryOutcomeReport{Outcome: "blocked", DiagnosticCode: "windows_execution_unready", ProcessState: "not_started"}}); err != nil {
				t.Fatal(err)
			}
			if err = f.s.ReportNodePresence(ctx, f.node, pending); err != nil {
				t.Fatal(err)
			}
			if err = f.s.ReportNodePresence(ctx, f.node, ready); err != nil {
				t.Fatal(err)
			}
			if err = f.w.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			last := f.snapshot(t)
			if last.Tasks[0].DeliveryOutcome.ResumeAuthorized || len(last.Runs) != 2 {
				t.Fatal("repeated automatic grant", last.Tasks[0])
			}
		})
	}
}
