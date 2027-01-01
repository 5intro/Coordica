package app

import (
	"context"
	"reflect"
	"testing"
	"time"

	"coordica/internal/domain"
)

func TestRepositoryBackoffRetainsTaskAndSurvivesIntegratorRestart(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	now := time.Now().UTC()
	f.s.Now = func() time.Time { return now }
	if _, err := f.w.Base(ctx); err != nil {
		t.Fatal(err)
	}
	itGit(t, f.g.GitPath, f.remote, "update-ref", "-d", "refs/heads/main")
	req := domain.ClaimRequest{Capabilities: recoveryCapabilities("codex")}
	if _, err := f.w.Claim(ctx, f.node, "pending-original", req); !repositoryUnavailableError(err) {
		t.Fatal("missing safe failure", err)
	}
	first := f.snapshot(t)
	if first.RepositoryNetworkIssue == nil || first.RepositoryNetworkIssue.Stage != "claim_baseline" || first.RepositoryNetworkIssue.Failures != 1 || len(first.Runs) != 0 || first.Tasks[0].State != "ready" {
		t.Fatal("failure changed execution or missing diagnostic", first.RepositoryNetworkIssue)
	}
	restarted := &Integrator{Service: f.s, Git: f.g}
	if _, err := restarted.Claim(ctx, f.node, "pending-original", req); !repositoryUnavailableError(err) {
		t.Fatal("lost backoff", err)
	}
	if !reflect.DeepEqual(first.RepositoryNetworkIssue, f.snapshot(t).RepositoryNetworkIssue) {
		t.Fatal("poll increased retry count")
	}
	itGit(t, f.g.GitPath, f.remote, "update-ref", "refs/heads/main", string(f.b))
	now = now.Add(3 * time.Second)
	issue, err := restarted.RetryRepositoryNetwork(ctx, f.owner)
	if err != nil || issue != nil || f.snapshot(t).RepositoryNetworkIssue != nil {
		t.Fatal("manual verified recovery failed", err, issue)
	}
	raw, err := restarted.Claim(ctx, f.node, "pending-original", req)
	a := itDecode[*domain.Assignment](t, raw, err)
	if a == nil || a.Run.Base != string(f.b) || len(f.snapshot(t).Runs) != 1 {
		t.Fatal("original work not dispatched exactly once")
	}
	replay, err := restarted.Claim(ctx, f.node, "pending-original", req)
	if err != nil || string(replay) != string(raw) || len(f.snapshot(t).Runs) != 1 {
		t.Fatal("duplicate claim", err)
	}
}

func TestCandidatePreparationNetworkFailureKeepsAcceptedMaterial(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	now := time.Now().UTC()
	f.s.Now = func() time.Time { return now }
	f.implementUntilHandoff(t, "src/feature.txt", false)
	before := f.snapshot(t)
	c := f.candidate(t)
	itGit(t, f.g.GitPath, f.remote, "update-ref", "-d", "refs/heads/main")
	if err := f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	after := f.snapshot(t)
	if after.RepositoryNetworkIssue == nil || after.RepositoryNetworkIssue.Stage != "candidate_prepare" || !reflect.DeepEqual(before.Candidates, after.Candidates) || !reflect.DeepEqual(before.Tasks, after.Tasks) || len(after.Runs) != 1 {
		t.Fatal("accepted candidate or task changed on transient fetch failure", after.RepositoryNetworkIssue)
	}
	itGit(t, f.g.GitPath, f.remote, "update-ref", "refs/heads/main", string(f.b))
	now = now.Add(6 * time.Second)
	restarted := &Integrator{Service: f.s, Git: f.g}
	if err := restarted.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	after = f.snapshot(t)
	if after.RepositoryNetworkIssue != nil || len(after.Candidates) != 1 || after.Candidates[0].ID != c.ID || after.Candidates[0].Commit == "" || len(after.Runs) != 1 {
		t.Fatal("candidate recovery lost material or duplicated development", after.RepositoryNetworkIssue)
	}
}
