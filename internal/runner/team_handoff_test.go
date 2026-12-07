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
	"reflect"
	"testing"

	"coordica/internal/agent"
	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestTeamRunnerRecoversReceiptWhilePeerCompletes(t *testing.T) {
	t.Run("request_lost_before_commit", func(t *testing.T) { testTeamReceiptLoss(t, false) })
	t.Run("response_lost_after_commit", func(t *testing.T) { testTeamReceiptLoss(t, true) })
}

func testTeamReceiptLoss(t *testing.T, loseResponse bool) {
	ctx := context.Background()
	a := newIntentFixture(t)
	b := secondHandoffNode(t, a)
	delivery := &droppedHandoff{loseResponse: loseResponse}
	delivery.wrap(t, a)
	writesA := countHandoffExecutions(a, "test/greeting.test.mjs")
	writesB := countHandoffExecutions(b, "src/greeting.mjs")
	a.perform(ctx)
	if delivery.attempts != 1 {
		t.Fatalf("A attempted completion %d times before recovery", delivery.attempts)
	}
	sent := delivery.pendingReceipt(t, a)
	original := handoffOutcome(t, a.snapshot(t), a, loseResponse)
	b.perform(ctx)
	before := a.snapshot(t)
	peerCandidate := handoffOutcome(t, before, b, true)
	if loseResponse {
		reopenHandoffCenter(t, a, b)
		assertHandoffLedgerUnchanged(t, before, a.snapshot(t))
		delivery.wrap(t, a)
	}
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
	if loseResponse {
		assertHandoffLedgerUnchanged(t, before, a.snapshot(t))
	}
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
	if candidate.Head != sent.Head || loseResponse && candidate.ID != original.ID || peerAfter.ID != peerCandidate.ID || peerAfter.Head != peerCandidate.Head {
		t.Fatal("recovery changed the fixed candidate or affected the other node")
	}
	if _, err = os.Stat(restarted.spoolPath(a.record.Assignment.Run.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("acknowledged spool remains: %v", err)
	}
	wantCenterCalls := 1
	if loseResponse {
		wantCenterCalls = 2
	}
	if *writesA != 1 || *writesB != 1 || delivery.attempts != 2 || a.completeCalls != wantCenterCalls ||
		b.completeCalls != 1 || a.artifactCalls != 1 || b.artifactCalls != 1 {
		t.Fatal("expected one execution, artifact and accepted completion per node, and one extra A delivery attempt")
	}
}

// Rebind both authenticated routes to a new service using the original files.
func reopenHandoffCenter(t *testing.T, a, b *intentFixture) {
	t.Helper()
	if err := a.s.DB.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(a.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	service := app.New(db, a.s.Dir)
	for _, node := range []*intentFixture{a, b} {
		node.s = service
		node.r.http.Transport = intentHTTPTransport(t, node, node.inputBundle, node.record.Assignment.Run.ID)
	}
}

func assertHandoffLedgerUnchanged(t *testing.T, before, after domain.Snapshot) {
	t.Helper()
	if !reflect.DeepEqual(before.Events, after.Events) {
		t.Fatal("the original audit events changed after commit")
	}
	if !reflect.DeepEqual(before.Tasks, after.Tasks) || !reflect.DeepEqual(before.Runs, after.Runs) ||
		!reflect.DeepEqual(before.Candidates, after.Candidates) || !reflect.DeepEqual(before.Project, after.Project) {
		t.Fatal("committed task, run, candidate or project accounting changed")
	}
}

type droppedHandoff struct {
	loseResponse bool
	body         []byte
	attempts     int
}

func (d *droppedHandoff) pendingReceipt(t *testing.T, a *intentFixture) domain.CompleteRequest {
	t.Helper()
	var pending spool
	if err := readJSON(a.r.spoolPath(a.record.Assignment.Run.ID), &pending); err != nil {
		t.Fatal(err)
	}
	var sent domain.CompleteRequest
	if err := json.Unmarshal(d.body, &sent); err != nil {
		t.Fatal(err)
	}
	if pending.Request == nil || pending.Acknowledged || !sent.Quiescent || sent.Status != "succeeded" || sent.ArtifactID == "" || sent.Head == "" ||
		pending.Assignment.Task.ID != a.record.Assignment.Task.ID || pending.Assignment.Run.ID != a.record.Assignment.Run.ID ||
		pending.Assignment.Run.NodeID != a.node.NodeID || sent.Generation != a.record.Assignment.Run.Generation ||
		pending.Key != a.record.Key || !reflect.DeepEqual(*pending.Request, sent) {
		t.Fatal("missing original durable success and stop receipt on A")
	}
	return sent
}

func (d *droppedHandoff) wrap(t *testing.T, a *intentFixture) {
	t.Helper()
	route := a.r.http.Transport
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
		d.attempts++
		if d.attempts == 1 {
			d.body = body
			if !d.loseResponse {
				return nil, io.ErrUnexpectedEOF
			}
		} else if !bytes.Equal(body, d.body) {
			t.Fatal("completion body changed after restart")
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		resp, err := route.RoundTrip(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			t.Fatalf("expected Center to acknowledge completion, got %d", resp.StatusCode)
		}
		if d.attempts == 1 {
			resp.Body.Close()
			return nil, io.ErrUnexpectedEOF
		}
		// Center has replied to the replay, but the restarted Runner hasn't received that reply yet.
		d.pendingReceipt(t, a)
		return resp, nil
	})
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
	runs, claims, completions, candidates := 0, 0, 0, 0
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
		if e.ObjectID == want.ID && e.Actor == want.NodeID {
			switch e.Kind {
			case "run.claimed":
				claims++
			case "run.completed":
				completions++
			}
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
	if runs != 1 || claims != 1 || complete && (candidates != 1 || completions != 1) || !complete && (candidates != 0 || completions != 0) {
		t.Fatalf("task %s: runs=%d claims=%d completions=%d candidates=%d", want.TaskID, runs, claims, completions, candidates)
	}
	return result
}
