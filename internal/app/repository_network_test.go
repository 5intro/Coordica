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
	hold := after.Candidates[0].IntegrationHold
	if after.RepositoryNetworkIssue == nil || hold == nil || hold.Stage != "prepare" || !hold.SharedRepository || !hold.RetryAt.Equal(after.RepositoryNetworkIssue.RetryAt) {
		t.Fatal("missing shared preparation hold", hold)
	}
	after.Candidates[0].IntegrationHold = nil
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

func TestRepositoryBackoffDoesNotStarvePreparedCandidates(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	source := f.implementUntilHandoff(t, "src/first.txt", false)
	first := f.candidateForTask(t, source.Task.ID)
	raw, err := f.s.CreateTask(ctx, f.owner, "second-draft", domain.Task{Title: "Other work", Description: "Add second file", Acceptance: "Second file exists", AllowedPaths: []string{"src/**"}, Tool: "codex", BudgetSeconds: 14400, MaxRunSeconds: 3600, MaxRepairs: 2, MaxRetries: 2})
	secondTask := itDecode[domain.Task](t, raw, err)
	if _, err = f.s.TaskAction(ctx, f.owner, "second-approve", secondTask.ID, "approve", domain.VersionRequest{ExpectedVersion: secondTask.Version}); err != nil {
		t.Fatal(err)
	}
	other := f.implementUntilHandoff(t, "src/second.txt", false)
	second := f.candidateForTask(t, other.Task.ID)
	if err = f.w.prepare(ctx, second); err != nil {
		t.Fatal(err)
	}
	second = f.candidateForTask(t, other.Task.ID)
	if second.State != "prechecking" {
		t.Fatal("fixture second candidate not prepared", second.State)
	}
	// First accepted candidate precedes the prepared second candidate in the
	// durable candidate list. A remote outage must not starve local checks.
	itGit(t, f.g.GitPath, f.remote, "update-ref", "-d", "refs/heads/main")
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	after := f.snapshot(t)
	persisted := f.candidateForTask(t, source.Task.ID)
	if persisted.IntegrationHold == nil || persisted.IntegrationHold.Stage != "prepare" || !persisted.IntegrationHold.SharedRepository {
		t.Fatal("missing candidate transport hold", persisted.IntegrationHold)
	}
	persisted.IntegrationHold = nil
	if after.RepositoryNetworkIssue == nil || after.RepositoryNetworkIssue.Failures != 1 || !reflect.DeepEqual(first, persisted) {
		t.Fatal("first candidate or retry receipt not preserved")
	}
	got := f.candidateForTask(t, other.Task.ID)
	if got.State != "reviewing" || len(after.Runs) != 3 {
		t.Fatal("prepared candidate starved by unrelated repo outage", got.State, len(after.Runs))
	}
}
