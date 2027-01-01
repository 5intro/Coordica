package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"testing"
	"time"
)

func TestUpdateReadinessMaterialVerificationDoesNotHoldStore(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	f := newITFixture(t)
	f.implement(t, "src/feature.txt")
	f.reviewAndValidate(t)
	calls := 0
	r := f.s.updateReadinessWithVerifier(ctx, "activation", true, true, func(context.Context, updateMaterialCheck, bool) bool { calls++; return true })
	if r.Ready || calls != 0 {
		t.Fatal("active project invoked material verifier", calls, r.Ready)
	}
	p, e := f.s.Project(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.ProjectAction(ctx, f.owner, "pause-for-material", "pause", domain.VersionRequest{ExpectedVersion: p.Version}); e != nil {
		t.Fatal(e)
	}
	if r = f.s.UpdateReadiness(ctx, "activation", true, true); !r.Ready {
		t.Fatal(r)
	}
	c := f.candidate(t)
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan domain.UpdateReadiness, 1)
	go func() {
		done <- f.s.updateReadinessWithVerifier(ctx, "activation", true, true, func(c context.Context, m updateMaterialCheck, verify bool) bool {
			close(entered)
			select {
			case <-release:
				return f.s.verifyUpdateMaterial(c, m, verify)
			case <-c.Done():
				return false
			}
		})
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("verifier not entered")
	}
	updated := make(chan error, 1)
	go func() {
		updated <- f.s.DB.Update(ctx, func(tx *store.Tx) error {
			var current domain.Candidate
			if e := tx.Get("candidate", c.ID, &current); e != nil {
				return e
			}
			current.Version++
			return tx.Put("candidate", c.ID, current)
		})
	}()
	select {
	case e = <-updated:
		if e != nil {
			close(release)
			t.Fatal(e)
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("store write blocked by slow verifier")
	}
	close(release)
	select {
	case r = <-done:
		if r.Ready || len(r.Blockers) == 0 || r.Blockers[0].Code != "readiness_changed" {
			t.Fatal("stale material accepted", r)
		}
	case <-ctx.Done():
		t.Fatal("readiness did not complete")
	}
}
