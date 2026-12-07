package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"coordica/internal/agent"
	"coordica/internal/domain"
)

func TestTeamRunnerRecoversReceiptWhilePeerCompletes(t *testing.T) {
	ctx := context.Background()
	a := newIntentFixture(t)
	b := secondHandoffNode(t, a)
	delivery := dropFirstTeamCompletion(t, a)
	writesA := countHandoffExecutions(a, "test/greeting.test.mjs")
	writesB := countHandoffExecutions(b, "src/greeting.mjs")
	a.perform(ctx)
	if delivery.attempts != 1 || a.completeCalls != 0 {
		t.Fatal("expected one dropped request before Center received it")
	}
	var pending spool
	if err := readJSON(a.r.spoolPath(a.record.Assignment.Run.ID), &pending); err != nil {
		t.Fatal(err)
	}
	var sent domain.CompleteRequest
	if err := json.Unmarshal(delivery.body, &sent); err != nil {
		t.Fatal(err)
	}
	if pending.Request == nil || pending.Acknowledged || !sent.Quiescent || sent.Status != "succeeded" || sent.ArtifactID == "" || sent.Head == "" ||
		pending.Key != a.record.Key || pending.Request.Head != sent.Head || pending.Request.Generation != a.record.Assignment.Run.Generation {
		t.Fatal("missing original durable success and stop receipt on A")
	}
	b.perform(ctx)
	before := a.snapshot(t)
	handoffOutcome(t, before, a, false)
	peerCandidate := handoffOutcome(t, before, b, true)
	restarted, err := New(a.r.Config())
	if err != nil {
		t.Fatal(err)
	}
	restarted.http.Transport = a.r.http.Transport
	restarted.execute = a.r.execute
	restarted.OnEvent = func(Event) {}
	if err = restarted.recoverRecords(ctx); err != nil {
		t.Fatal(err)
	}
	restarted.flush(ctx)
	for _, node := range []*intentFixture{a, b} {
		raw, err := node.s.Claim(ctx, node.node, "poll-after-handoff", domain.ClaimRequest{
			ProgressVersion: domain.ProgressVersion, AssignmentContextVersion: domain.AssignmentContextVersion,
			Capabilities: []domain.Capability{{Tool: "codex", Available: true, Structured: true, Cancel: true}},
		}, node.base.String())
		if decodeIntent[*domain.Assignment](t, raw, err) != nil {
			t.Fatal("a completed task was granted again")
		}
	}
	after := a.snapshot(t)
	candidate := handoffOutcome(t, after, a, true)
	peerAfter := handoffOutcome(t, after, b, true)
	if candidate.Head != sent.Head || peerAfter.ID != peerCandidate.ID || peerAfter.Head != peerCandidate.Head {
		t.Fatal("recovery changed the fixed candidate or affected the other node")
	}
	if _, err = os.Stat(restarted.spoolPath(a.record.Assignment.Run.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("acknowledged spool remains: %v", err)
	}
	if *writesA != 1 || *writesB != 1 || delivery.attempts != 2 || a.completeCalls != 1 || b.completeCalls != 1 || a.artifactCalls != 1 || b.artifactCalls != 1 {
		t.Fatal("expected one execution, artifact and accepted completion per node, and one extra A delivery attempt")
	}
}

type droppedHandoff struct {
	body     []byte
	attempts int
}

func dropFirstTeamCompletion(t *testing.T, a *intentFixture) *droppedHandoff {
	t.Helper()
	// Drop A's completion before the real Center handler. Other endpoints and B
	// keep their normal authenticated transport to the same SQLite-backed Center.
	route := a.r.http.Transport
	delivery := &droppedHandoff{}
	a.r.http.Transport = intentTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/v1/runs/"+a.record.Assignment.Run.ID+"/complete" {
			return route.RoundTrip(req)
		}
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		req.Body.Close()
		if req.Method != http.MethodPost || req.Header.Get("Idempotency-Key") != a.record.Key {
			t.Fatal("completion identity changed")
		}
		delivery.attempts++
		if delivery.attempts == 1 {
			delivery.body = body
			return nil, io.ErrUnexpectedEOF
		}
		if !bytes.Equal(body, delivery.body) {
			t.Fatal("completion body changed after restart")
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		return route.RoundTrip(req)
	})
	return delivery
}

func secondHandoffNode(t *testing.T, a *intentFixture) *intentFixture {
	t.Helper()
	ctx := context.Background()
	draft, err := a.s.CreateTask(ctx, a.owner, "second-task", domain.Task{
		Title: "Second greeting", Description: "Update the independent source file", Acceptance: "Produce one scoped candidate",
		AllowedPaths: []string{"src/greeting.mjs"}, RequirementIDs: a.record.Assignment.Task.RequirementIDs,
		Tool: "codex", BudgetSeconds: 300, MaxRunSeconds: 60,
	})
	task := decodeIntent[domain.Task](t, draft, err)
	if _, err = a.s.TaskAction(ctx, a.owner, "second-approve", task.ID, "approve", domain.VersionRequest{ExpectedVersion: task.Version}); err != nil {
		t.Fatal(err)
	}
	b := &intentFixture{s: a.s, owner: a.owner, base: a.base, inputBundle: a.inputBundle}
	connectIntentRunner(t, b, t.TempDir(), "Second Runner")
	if b.record.Assignment.Task.ID != task.ID || b.node.NodeID == a.node.NodeID || b.record.Assignment.Run.ID == a.record.Assignment.Run.ID {
		t.Fatal("expected two distinct node assignments")
	}
	return b
}

func countHandoffExecutions(f *intentFixture, path string) *int {
	count := 0
	f.r.execute = func(_ context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
		count++
		err := os.WriteFile(filepath.Join(req.WorkDir, filepath.FromSlash(path)), []byte("// scoped fixture change\n"), 0600)
		return agent.Result{TreeStopped: true, OutputText: `{"version":1,"status":"completed","requested_paths":[],"reason":"","summary":"Scoped change"}`}, err
	}
	return &count
}

func handoffOutcome(t *testing.T, s domain.Snapshot, f *intentFixture, complete bool) domain.Candidate {
	t.Helper()
	want := f.record.Assignment.Run
	runs, claims, candidates := 0, 0, 0
	for _, r := range s.Runs {
		if r.TaskID != want.TaskID || r.Kind != "implement" {
			continue
		}
		runs++
		if r.ID != want.ID || r.NodeID != want.NodeID || r.Generation != want.Generation || r.Quiescent != complete ||
			complete && r.State != "succeeded" || !complete && r.State != "running" {
			t.Fatalf("unexpected state for original Run %s: %s, quiescent=%v", want.ID, r.State, r.Quiescent)
		}
	}
	for _, e := range s.Events {
		if e.Kind == "run.claimed" && e.ObjectID == want.ID && e.Actor == want.NodeID {
			claims++
		}
	}
	var result domain.Candidate
	for _, c := range s.Candidates {
		if c.TaskID != want.TaskID {
			continue
		}
		candidates++
		result = c
		if c.SourceRunID != want.ID || c.ID == "" || c.Head == "" {
			t.Fatal("candidate lacks original Run or fixed head")
		}
	}
	if runs != 1 || claims != 1 || complete && candidates != 1 || !complete && candidates != 0 {
		t.Fatalf("task %s: runs=%d claims=%d candidates=%d", want.TaskID, runs, claims, candidates)
	}
	return result
}
