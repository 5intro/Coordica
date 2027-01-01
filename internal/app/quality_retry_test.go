package app

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
)

func TestQualityLandingIOFailurePreservesReviewedCandidateAndRetries(t *testing.T) {
	f := newITFixture(t)
	f.implement(t, "src/feature.txt")
	f.reviewAndValidate(t)
	now := f.s.Now()
	f.s.Now = func() time.Time { return now }
	before := f.snapshot(t)
	candidate := f.candidate(t)
	f.w.Git = gitops.New(filepath.Join(t.TempDir(), "missing-git"))
	if err := f.w.Tick(context.Background()); err == nil {
		t.Fatal("unavailable Git scan allowed landing")
	}
	after := f.snapshot(t)
	hold := after.Candidates[0].IntegrationHold
	if hold == nil || hold.Stage != "pre_intent_gate" || hold.Commit != candidate.Commit || !hold.RetryAt.After(now) {
		t.Fatal("missing exact operational hold", hold)
	}
	after.Candidates[0].IntegrationHold = nil
	if !reflect.DeepEqual(before.Candidates, after.Candidates) || !reflect.DeepEqual(before.Tasks, after.Tasks) {
		t.Fatal("operational scan error discarded review or consumed repair attempts", before.Tasks, after.Tasks)
	}
	if before.Project.UsedSeconds != after.Project.UsedSeconds || before.Project.ReservedSeconds != after.Project.ReservedSeconds {
		t.Fatal("scan failure changed cumulative accounting")
	}
	f.w.Git = f.g
	now = hold.RetryAt.Add(time.Second)
	if err := f.w.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	landed := f.candidate(t)
	if landed.ID != candidate.ID || landed.Commit != candidate.Commit || landed.State != "landed" {
		t.Fatal("retry failed to land the original reviewed candidate", landed)
	}
}

func TestCheckPlanInfrastructureFailuresPreserveCandidate(t *testing.T) {
	for _, failure := range []error{errors.New("temporary Git diff failure"), domain.Fail("database", "read failed")} {
		f := newITFixture(t)
		f.implement(t, "src/feature.txt")
		before := f.snapshot(t)
		candidate := f.candidate(t)
		if err := candidateCheckFailure(context.Background(), f.w, candidate, failure); !errors.Is(err, failure) {
			t.Error("operational failure was not returned unchanged", err)
		}
		after := f.snapshot(t)
		if !reflect.DeepEqual(before.Candidates, after.Candidates) || !reflect.DeepEqual(before.Tasks, after.Tasks) {
			t.Error("check-plan infrastructure failure discarded candidate or consumed a repair")
		}
	}
}

func TestQualityPreparationFailurePreservesCandidate(t *testing.T) {
	f := newITFixture(t)
	f.implement(t, "src/feature.txt")
	before := f.snapshot(t)
	c := f.candidate(t)
	f.w.Git = gitops.New(filepath.Join(t.TempDir(), "missing-git"))
	_, err := candidateCheckPlan(context.Background(), f.w, *before.Project, &c)
	var scan *qualityScanFailure
	if !errors.As(err, &scan) {
		t.Fatal("scan failure lost its source", err)
	}
	if err = candidateCheckFailure(context.Background(), f.w, c, err); err == nil {
		t.Fatal("unavailable quality check silently passed")
	}
	after := f.snapshot(t)
	if !reflect.DeepEqual(before.Candidates, after.Candidates) || !reflect.DeepEqual(before.Tasks, after.Tasks) {
		t.Fatal("preparation error consumed a repair attempt")
	}
}
