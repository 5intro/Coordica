package app

import (
	"context"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// Real Git and a persisted synthetic history. The old repair referred to an
// intentionally invalidated candidate. A newer ordinary implementation is
// valid against the current main; ascending record order must not validate
// historical inputs before it discovers that newest implementation.
func TestScopePreviewValidatesOnlyLatestImplementationGeneration(t *testing.T) {
	for _, latestStale := range []bool{false, true} {
		name := "historical_stale"
		if latestStale {
			name = "latest_stale"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			f := newITFixture(t)
			f.implement(t, "src/feature.txt")
			candidate := f.candidate(t)
			review := f.claim(t, "review")
			if _, err := f.s.Complete(ctx, f.node, "reject", review.Run.ID, domain.CompleteRequest{Generation: review.Run.Generation, Status: "succeeded", Quiescent: true, Review: testReview(review, domain.Review{Candidate: candidate.Commit, Verdict: "changes_requested", Summary: "Revise", Findings: []string{"Fix defect"}})}); err != nil {
				t.Fatal(err)
			}
			repair := f.claim(t, "implement")
			if repair.Run.CandidateID != candidate.ID || repair.Run.Base != candidate.Commit {
				t.Fatal("fixture repair did not bind candidate")
			}
			// Freeze a realistic stale repair record and a fresh ordinary execution
			// after replacement. No operation on real workspaces or remote repos.
			var task domain.Task
			if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
				if err := tx.Get("task", repair.Task.ID, &task); err != nil {
					return err
				}
				var old domain.Run
				if err := tx.Get("run", repair.Run.ID, &old); err != nil {
					return err
				}
				old.State = "stopped"
				old.Quiescent = true
				if err := tx.Put("run", old.ID, old); err != nil {
					return err
				}
				candidate.State = "invalidated"
				candidate.Version++
				if err := tx.Put("candidate", candidate.ID, candidate); err != nil {
					return err
				}
				latest := old
				latest.ID = "run_newest_scope_preview"
				latest.Generation++
				latest.State = "running"
				latest.Quiescent = false
				latest.Version = 1
				if !latestStale {
					latest.CandidateID = ""
					latest.Base = string(f.b)
				}
				task.Generation = latest.Generation
				task.CurrentRunID = latest.ID
				task.Version++
				if err := tx.Put("task", task.ID, task); err != nil {
					return err
				}
				return tx.Put("run", latest.ID, latest)
			}); err != nil {
				t.Fatal(err)
			}
			preview, err := f.w.PreviewTaskScope(ctx, f.owner, domain.TaskScopePreviewRequest{TaskID: task.ID, ExpectedVersion: task.Version, AllowedPaths: []string{"src/base.txt", "src/future.txt"}})
			if latestStale {
				if err == nil || preview.Complete {
					t.Fatalf("stale most-recent repair accepted: %+v %v", preview, err)
				}
			} else if err != nil || !preview.Complete || preview.BaseCommit != string(f.b) || len(preview.BlockedPaths) != 0 || !containsPaths(preview.Paths, []string{"src/base.txt", "src/future.txt"}) {
				t.Fatalf("older stale repair blocked valid latest tree preview: %+v %v", preview, err)
			}
		})
	}
}
