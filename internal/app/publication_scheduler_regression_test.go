package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

// Both candidates are actual local synthetic Git artifacts. First is fixed and
// reviewed; second has a fixed candidate but has not received local checks.
func publicationFairnessFixture(t *testing.T) (*itFixture, domain.Candidate, domain.Candidate) {
	t.Helper()
	return acceptedPublicationFairnessFixture(t, true)
}

func acceptedPublicationFairnessFixture(t *testing.T, prepare bool) (*itFixture, domain.Candidate, domain.Candidate) {
	t.Helper()
	f := newITFixture(t)
	firstSource := f.implement(t, "src/feature.txt")
	f.reviewAndValidate(t)
	first := f.candidateForTask(t, firstSource.Task.ID)
	raw, err := f.s.CreateTask(context.Background(), f.owner, "second-publication-fixture", domain.Task{Title: "Other work", Description: "Add second file", Acceptance: "Second file exists", AllowedPaths: []string{"src/**"}, Tool: "codex", BudgetSeconds: 14400, MaxRunSeconds: 3600, MaxRepairs: 2, MaxRetries: 2})
	task := itDecode[domain.Task](t, raw, err)
	if _, err = f.s.TaskAction(context.Background(), f.owner, "second-publication-approve", task.ID, "approve", domain.VersionRequest{ExpectedVersion: task.Version}); err != nil {
		t.Fatal(err)
	}
	other := f.implementUntilHandoff(t, "src/second.txt", false)
	second := f.candidateForTask(t, other.Task.ID)
	if prepare {
		if err = f.w.prepare(context.Background(), second); err != nil {
			t.Fatal(err)
		}
		second = f.candidateForTask(t, other.Task.ID)
	}
	if first.State != "ready_to_land" || prepare && second.State != "prechecking" || !prepare && second.State != "accepted" {
		t.Fatal(first.State, second.State)
	}
	return f, first, second
}

func TestPublicationSchedulerReadFailureAllowsIndependentValidation(t *testing.T) {
	ctx := context.Background()
	f, first, second := publicationFairnessFixture(t)
	now := time.Now().UTC()
	f.s.Now = func() time.Time { return now }
	// Missing remote ref is a portable failure of the real read-only Query,
	// including Windows. No network, token, TLS relaxation or real repository.
	itGit(t, f.g.GitPath, f.remote, "update-ref", "-d", "refs/heads/main")
	_ = f.w.Tick(ctx)
	if got := f.candidateForTask(t, second.TaskID); got.State != "reviewing" {
		t.Fatalf("independent local validation starved on main read failure: %s", got.State)
	}
	if got := f.candidateForTask(t, first.TaskID); got.Commit != first.Commit || got.Review == nil || got.State != "ready_to_land" {
		t.Fatalf("remote read failure lost fixed candidate: %+v", got)
	}
	// Replace the Integrator and change the remote main while first was waiting.
	// Recovery must invalidate the stale fixed candidate rather than publish it.
	other := filepath.Join(t.TempDir(), "other")
	if err := f.g.CloneSnapshot(ctx, filepath.Join(f.s.Dir, "inputs", first.SourceRunID+".bundle"), f.b, other); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "src", "other.txt"), []byte("main changed"), 0600); err != nil {
		t.Fatal(err)
	}
	head, err := f.g.CommitAll(ctx, other, "other change", gitops.Identity{})
	if err != nil {
		t.Fatal(err)
	}
	itGit(t, f.g.GitPath, other, "push", "--", f.remote, string(head)+":refs/heads/main")
	f.w = &Integrator{Service: f.s, Git: f.g}
	now = now.Add(2 * time.Hour)
	for i := 0; i < 4; i++ {
		_ = f.w.Tick(ctx)
	}
	actual, err := f.g.Query(ctx, f.remote, "refs/heads/main")
	if err != nil || actual != head {
		t.Fatalf("stale candidate modified remote main %s / %v", actual, err)
	}
	if got := f.candidateForTask(t, first.TaskID); got.Review != nil && got.Review.Candidate == first.Commit {
		t.Fatalf("stale review retained after main changed: %s", got.State)
	}
}

func TestPublicationSchedulerNoopGateAllowsIndependentValidation(t *testing.T) {
	ctx := context.Background()
	f, first, second := publicationFairnessFixture(t)
	// Simulate a candidate now recognized as protected before landing; this is
	// a genuine durable preland guard in land(), not a fabricated method error.
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var c domain.Candidate
		if err := tx.Get("candidate", first.ID, &c); err != nil {
			return err
		}
		c.Protected = true
		c.ApprovedCommit = ""
		return tx.Put("candidate", c.ID, c)
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.candidateForTask(t, second.TaskID); got.State != "reviewing" {
		t.Fatalf("unmet first preland gate starved independent validation: %s", got.State)
	}
	if got := f.candidateForTask(t, first.TaskID); got.State != "ready_to_land" || got.ApprovedCommit != "" {
		t.Fatalf("preland gate bypassed: %+v", got)
	}
	actual, err := f.g.Query(ctx, f.remote, "refs/heads/main")
	if err != nil || actual != f.b {
		t.Fatalf("remote unexpectedly updated: %s %v", actual, err)
	}
}

func TestPublicationSchedulerUnknownResultRetainsIntentAndAllowsLocalValidation(t *testing.T) {
	ctx := context.Background()
	f, first, second := publicationFairnessFixture(t)
	now := time.Now().UTC()
	f.s.Now = func() time.Time { return now }
	// Simulate the exact durable boundary: intent written, local remote applied,
	// but response lost before the application could acknowledge the publication.
	in := domain.Intent{ID: "op_lost_publication_fixture", CandidateID: first.ID, Expected: first.Main, Desired: first.Commit, State: "unknown", CreatedAt: now}
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var c domain.Candidate
		if err := tx.Get("candidate", first.ID, &c); err != nil {
			return err
		}
		c.State = "reconciling"
		if err := tx.Put("candidate", c.ID, c); err != nil {
			return err
		}
		return tx.Put("intent", in.ID, in)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.g.Publish(ctx, f.w.repo(), f.remote, "refs/heads/main", gitops.OID(in.Expected), gitops.OID(in.Desired)); err != nil {
		t.Fatal(err)
	}
	itGit(t, f.g.GitPath, f.remote, "update-ref", "-d", "refs/heads/main")
	f.w = &Integrator{Service: f.s, Git: f.g}
	_ = f.w.Tick(ctx)
	if got := f.candidateForTask(t, second.TaskID); got.State != "reviewing" {
		t.Fatalf("unknown result starved independent fixed validation: %s", got.State)
	}
	assertIntent := func(state string) {
		t.Helper()
		if err := f.s.DB.View(ctx, func(tx *store.Tx) error {
			ins, err := store.List[domain.Intent](tx, "intent")
			if err != nil {
				return err
			}
			if len(ins) != 1 || ins[0].ID != in.ID || ins[0].State != state || ins[0].Desired != in.Desired {
				t.Fatalf("publication replayed/replaced: %+v", ins)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	assertIntent("unknown")
	itGit(t, f.g.GitPath, f.remote, "update-ref", "refs/heads/main", in.Desired)
	now = now.Add(2 * time.Hour)
	f.w = &Integrator{Service: f.s, Git: f.g}
	for i := 0; i < 3; i++ {
		if err := f.w.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	assertIntent("completed")
	if got := f.candidateForTask(t, first.TaskID); got.State != "landed" {
		t.Fatalf("original result not reconciled: %s", got.State)
	}
	actual, err := f.g.Query(ctx, f.remote, "refs/heads/main")
	if err != nil || string(actual) != in.Desired {
		t.Fatalf("replay changed remote: %s %v", actual, err)
	}
}

// Exercise libcurl/Git certificate verification against a local, deliberately
// untrusted TLS endpoint. This does not use or change the system trust store.
func TestPublicationSchedulerTLSFailureAllowsIndependentValidation(t *testing.T) {
	ctx := context.Background()
	f, first, second := publicationFairnessFixture(t)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("unexpected accepted untrusted certificate")
		http.Error(w, "synthetic endpoint", http.StatusForbidden)
	}))
	defer srv.Close()
	url := srv.URL + "/fixture.git"
	// Query through the same actual transport used by land().
	if _, err := f.g.Query(ctx, url, "refs/heads/main"); err == nil {
		t.Fatal("TLS verification unexpectedly succeeded")
	} else if code, _ := gitops.NetworkFailure(err); code != "tls" {
		t.Fatalf("untrusted certificate was not classified as TLS: %v (%s)", err, code)
	}
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		p.RepositoryURL = url
		if err := tx.Put("project", p.ID, p); err != nil {
			return err
		}
		// The fixture created its verified local objects from the bare endpoint.
		// Model the same approved fixture as configured for HTTPS from the start:
		// regenerate its synthetic normative baseline binding, rather than
		// accidentally testing invalid authorization instead of TLS failure.
		v, err := initialization(tx)
		if err != nil {
			return err
		}
		v.PolicyDigest = initializationPolicy(p)
		v.Digest = initializationDigest(v)
		v.ApprovedDigest = v.Digest
		if err := tx.Put("initialization", "current", v); err != nil {
			return err
		}
		tasks, err := store.List[domain.Task](tx, "task")
		if err != nil {
			return err
		}
		for _, task := range tasks {
			task.BaselineDigest = v.Digest
			if err := tx.Put("task", task.ID, task); err != nil {
				return err
			}
		}
		candidates, err := store.List[domain.Candidate](tx, "candidate")
		if err != nil {
			return err
		}
		for _, candidate := range candidates {
			candidate.BaselineDigest = v.Digest
			if err := tx.Put("candidate", candidate.ID, candidate); err != nil {
				return err
			}
		}
		runs, err := store.List[domain.Run](tx, "run")
		if err != nil {
			return err
		}
		for _, run := range runs {
			run.BaselineDigest = v.Digest
			if err := tx.Put("run", run.ID, run); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []domain.Candidate{f.candidateForTask(t, first.TaskID), f.candidateForTask(t, second.TaskID)} {
		if ok, err := f.w.eligible(ctx, candidate); err != nil || !ok {
			t.Fatalf("TLS fixture authority invalid: %v / %v", ok, err)
		}
	}
	_ = f.w.Tick(ctx)
	if got := f.candidateForTask(t, second.TaskID); got.State != "reviewing" {
		t.Fatalf("TLS failure starved local validation: %s", got.State)
	}
	if got := f.candidateForTask(t, first.TaskID); got.State != "ready_to_land" || got.Commit != first.Commit {
		t.Fatalf("TLS failure changed fixed authority: %+v", got)
	}
}
