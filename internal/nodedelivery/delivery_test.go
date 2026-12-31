package nodedelivery

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
)

type fakeRemote struct {
	branch                      gitops.OID
	facts                       domain.PullRequestStatus
	pushes, creates, merges     int
	lostPush, lostPR, lostMerge bool
}

func (f *fakeRemote) UpdateWorkBranch(_ context.Context, _, _, _ string, expected, desired gitops.OID) error {
	if f.branch == desired {
		return nil
	}
	if f.branch != expected {
		return gitops.ErrCAS
	}
	f.branch = desired
	f.pushes++
	if f.lostPush {
		f.lostPush = false
		return errors.New("lost push response")
	}
	return nil
}
func (f *fakeRemote) Ensure(_ context.Context, s domain.PullRequestSpec) (domain.PullRequestStatus, error) {
	if f.facts.Number == 0 {
		f.creates++
		f.facts = domain.PullRequestStatus{Number: 7, Branch: s.Branch, Head: s.Head, Base: s.Base, State: "open", CI: "pending"}
	}
	if f.lostPR {
		f.lostPR = false
		return domain.PullRequestStatus{}, errors.New("lost PR response")
	}
	return f.facts, nil
}
func (f *fakeRemote) Inspect(_ context.Context, _ domain.PullRequestSpec) (domain.PullRequestStatus, error) {
	return f.facts, nil
}
func (f *fakeRemote) Merge(_ context.Context, _ domain.PullRequestSpec) (string, error) {
	f.merges++
	f.facts.State = "merged"
	f.facts.MergeCommit = strings.Repeat("c", 40)
	if f.lostMerge {
		f.lostMerge = false
		return "", errors.New("lost merge response")
	}
	return f.facts.MergeCommit, nil
}

func fixture(t *testing.T) (Worker, Grant, *fakeRemote) {
	t.Helper()
	f := &fakeRemote{}
	g := Grant{DeliveryID: "delivery_1", ProjectID: "proj_1", TaskID: "task_1", NodeID: "node_a", RunID: "run_1", CandidateID: "cand_1", Generation: 1, AuthorizationVersion: 2, PolicyVersion: 3,
		Spec:   domain.PullRequestSpec{Repository: "owner/repo", Branch: "coordica/task_1", TargetBranch: "main", Head: strings.Repeat("a", 40), Base: strings.Repeat("b", 40), RequiredChecks: []string{"ci"}},
		Checks: []domain.Check{{Name: "test"}}}
	dir := t.TempDir()
	w := Worker{DataDir: dir, WorkDir: filepath.Join(dir, "work"), NodeID: g.NodeID, Branches: f, Pulls: f, Authorize: func(context.Context, Grant, string) error { return nil },
		Test: func(_ context.Context, g Grant) (Evidence, error) {
			return Evidence{Quiescent: true, Head: g.Spec.Head, Checks: []domain.CheckResult{{Name: "test", Passed: true, Output: "private"}}, SelfReview: "reviewed"}, nil
		}}
	return w, g, f
}

func step(t *testing.T, w Worker, g Grant, want string) Receipt {
	t.Helper()
	r, err := w.Advance(context.Background(), g)
	if err != nil || r.Stage != want {
		t.Fatalf("stage %s want %s: %v", r.Stage, want, err)
	}
	return r
}
func TestNodeDeliveryLostResponsesAndRestart(t *testing.T) {
	w, g, f := fixture(t)
	r := step(t, w, g, "branch_pending")
	if r.Evidence.Checks[0].Output != "" {
		t.Fatal("raw output persisted")
	}
	f.lostPush = true
	if _, err := w.Advance(context.Background(), g); err == nil {
		t.Fatal("missing network error")
	}
	step(t, w, g, "pr_pending")
	f.lostPR = true
	if _, err := w.Advance(context.Background(), g); err == nil {
		t.Fatal("missing network error")
	}
	step(t, w, g, "review_wait")
	if _, err := w.Advance(context.Background(), g); !errors.Is(err, domain.ErrPublicationNotReady) {
		t.Fatal(err)
	}
	f.facts.CI = "success"
	f.facts.MergeReady = true
	f.lostMerge = true
	if _, err := w.Advance(context.Background(), g); err == nil {
		t.Fatal("missing network error")
	}
	step(t, w, g, "merged")
	step(t, w, g, "merged")
	if f.pushes != 1 || f.creates != 1 || f.merges != 1 {
		t.Fatalf("duplicate delivery: %+v", f)
	}
}
func TestNodeDeliveryRejectsWrongNodeRevocationAndSelfReview(t *testing.T) {
	w, g, f := fixture(t)
	other := g
	other.NodeID = "node_b"
	if _, err := w.Advance(context.Background(), other); err == nil {
		t.Fatal("other node used grant")
	}
	step(t, w, g, "branch_pending")
	w.Authorize = func(context.Context, Grant, string) error { return errors.New("revoked") }
	if _, err := w.Advance(context.Background(), g); err == nil || f.pushes != 0 {
		t.Fatal("revoked branch sent")
	}
	w.Authorize = func(context.Context, Grant, string) error { return nil }
	step(t, w, g, "pr_pending")
	step(t, w, g, "review_wait")
	f.facts.MergeReady = true
	f.facts.CI = "success"
	w.Authorize = func(_ context.Context, _ Grant, action string) error {
		if action == "merge" {
			return errors.New("independent review missing")
		}
		return nil
	}
	if _, err := w.Advance(context.Background(), g); err == nil || f.merges != 0 {
		t.Fatal("self-review replaced independent authority")
	}
	changed := g
	changed.Spec.Head = strings.Repeat("d", 40)
	if _, err := w.Advance(context.Background(), changed); err == nil {
		t.Fatal("replayed changed grant")
	}
}
func TestNodeDeliveryFailedChecksAndUnexpectedBranch(t *testing.T) {
	w, g, f := fixture(t)
	test := w.Test
	w.Test = func(context.Context, Grant) (Evidence, error) { return Evidence{}, nil }
	if _, err := w.Advance(context.Background(), g); err == nil || f.pushes != 0 {
		t.Fatal("failed tests published")
	}
	w.Test = test
	if _, err := w.Advance(context.Background(), g); err == nil {
		t.Fatal("failed test automatically reran")
	}
	g.Generation++
	step(t, w, g, "branch_pending")
	f.branch = gitops.OID(strings.Repeat("e", 40))
	if _, err := w.Advance(context.Background(), g); !errors.Is(err, gitops.ErrCAS) || f.pushes != 0 {
		t.Fatal("unexpected branch overwritten", err)
	}
}

func TestNodeDeliveryConcurrentReplay(t *testing.T) {
	w, g, f := fixture(t)
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() { _, err := w.Advance(context.Background(), g); errs <- err }()
	}
	for i := 0; i < 8; i++ {
		err := <-errs
		if err != nil && !errors.Is(err, domain.ErrPublicationNotReady) {
			t.Fatal(err)
		}
	}
	if f.pushes != 1 || f.creates != 1 || f.merges != 0 {
		t.Fatalf("unexpected remote mutations: %+v", f)
	}
}

func TestNodeDeliveryNeverDefinesProtectedTargetAsRewriteableBranch(t *testing.T) {
	w, g, f := fixture(t)
	g.Spec.TargetBranch = g.Spec.Branch
	if _, err := w.Advance(context.Background(), g); err == nil || f.pushes != 0 {
		t.Fatal("work branch is target branch")
	}
}
