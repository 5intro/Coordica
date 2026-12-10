package app

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func TestBoundInterviewConcurrentConfirmationAndRevision(t *testing.T) {
	for _, editFirst := range []bool{true, false} {
		name := "confirmation_first"
		if editFirst {
			name = "revision_first"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			s, a, r, request := boundInterviewFixture(t)
			raw, err := s.RequestInitialization(ctx, a, "start", request)
			started := decodeTest[domain.Initialization](t, raw, err)
			outcome := readyBoundInterview(t, s, started)
			var proposal domain.InitializationResult
			if err := json.Unmarshal([]byte(outcome.Output), &proposal); err != nil {
				t.Fatal(err)
			}
			proposal.Baseline.Requirements = r.Body
			worker := InitializationWorker{Service: s, Executor: initExecutor(proposal)}
			if err := worker.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			ready, err := s.Initialization(ctx, a)
			if err != nil || ready.Status != "awaiting_owner" {
				t.Fatalf("confirmation fixture is not ready: %v", err)
			}

			pending, resume := make(chan struct{}), make(chan struct{})
			var release sync.Once
			defer release.Do(func() { close(resume) })
			wait := func() {
				close(pending)
				select {
				case <-ctx.Done():
				case <-resume:
				}
			}
			if editFirst {
				// Wait after Confirm's first read, before its final write transaction.
				s.Source.(*analysisSourceFake).Revision = func(context.Context) (string, error) {
					wait()
					return "", gitops.ErrUnborn
				}
			} else {
				// Pause in Confirm's audit, while it still holds the write transaction.
				clock := s.Now
				var once sync.Once
				s.Now = func() time.Time {
					once.Do(wait)
					return clock()
				}
			}
			ticket := domain.InitializationConfirm{ExpectedVersion: ready.Version, Digest: ready.Digest}
			confirmDone := make(chan error, 1)
			go func() {
				_, e := s.ConfirmInitialization(ctx, a, "confirm", ticket)
				confirmDone <- e
			}()
			select {
			case <-pending:
			case <-ctx.Done():
				t.Fatal("confirmation did not reach the ordering barrier")
			}
			edit := domain.RequirementEdit{
				ExpectedVersion: r.Version, Title: r.Title, Body: "A separate second revision", Reason: "Owner revised the sample",
			}
			if editFirst {
				_, err = s.EditRequirement(ctx, a, "revise", r.ID, "revise", edit)
				release.Do(func() { close(resume) })
			} else {
				invoked, editDone := make(chan struct{}), make(chan error, 1)
				go func() {
					close(invoked)
					_, e := s.EditRequirement(ctx, a, "revise", r.ID, "revise", edit)
					editDone <- e
				}()
				<-invoked
				release.Do(func() { close(resume) })
				err = <-editDone
			}
			if err != nil {
				t.Fatal(err)
			}
			confirmationErr := <-confirmDone
			if editFirst && !errors.Is(confirmationErr, errInitializationRequirement) || !editFirst && confirmationErr != nil {
				t.Fatalf("confirmation after ordered competing write: %v", confirmationErr)
			}
			current, err := s.Initialization(ctx, a)
			if err != nil || current.SourceRequirement == nil || *current.SourceRequirement != *ready.SourceRequirement ||
				current.Digest != ready.Digest {
				t.Fatalf("confirmation rebound or replaced its original source: %v", err)
			}
			latest, err := s.RequirementDetail(ctx, a, r.ID, 0)
			if err != nil || latest.Requirement.ContentRevision != 2 || latest.Requirement.Body != edit.Body {
				t.Fatalf("competing revision was lost: %v", err)
			}
			if err := s.DB.View(ctx, func(tx *store.Tx) error {
				archives, e := store.List[domain.Initialization](tx, "initialization_baseline")
				if e != nil {
					return e
				}
				events, e := tx.Events(-1)
				if e != nil {
					return e
				}
				n := 0
				for _, event := range events {
					if event.Kind == "initialization.confirmed" {
						n++
					}
				}
				if editFirst {
					if n != 0 || len(archives) != 0 || current.ApprovedVersion != 0 || current.Status != "awaiting_owner" {
						t.Fatal("obsolete draft produced confirmation evidence")
					}
				} else if n != 1 || len(archives) != 1 || current.ApprovedBaseline == nil || current.ApprovedVersion != ready.Version ||
					current.ApprovedBaseline.Requirements != r.Body || archives[0].ApprovedDigest != ready.Digest ||
					archives[0].SourceRequirement == nil || *archives[0].SourceRequirement != *ready.SourceRequirement {
					t.Fatal("original v1 approval was lost or assigned to v2")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			snapshot, err := s.Snapshot(ctx, a)
			if err != nil || len(snapshot.Tasks) != 0 || len(snapshot.Runs) != 0 {
				t.Fatalf("interview acquired execution work: %v", err)
			}
			if verified := snapshot.InitializationSourceVerified; verified == nil || *verified == editFirst {
				t.Fatalf("expected archived verification only for the confirmed v1, got %v", verified)
			}
		})
	}
}
