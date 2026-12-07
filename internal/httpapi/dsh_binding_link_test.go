package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

func claimDSHLinkFixture(t *testing.T, f *boundaryFixture) (app.Actor, domain.Assignment) {
	t.Helper()
	ctx := t.Context()
	s := f.server.Service
	owner, err := s.Authenticate(ctx, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.CreateProject(ctx, owner, "dsh-link-project", domain.Project{
		Name: "DSH link", RepositoryURL: s.Dir, TargetBranch: "main",
		Checks: []domain.Check{{Name: "git", Command: "git", Args: []string{"status"}, TimeoutSeconds: 10}},
	})
	if err != nil {
		t.Fatal(err)
	}
	seedHTTPBaseline(t, s)
	raw, err := s.CreateTask(ctx, owner, "dsh-link-task", domain.Task{
		Title: "Scoped task", Description: "Change source", Acceptance: "Checks pass", AllowedPaths: []string{"src/**"}, HotResources: []string{"dsh-fixture-workspace"},
		Tool: "dsh", BudgetSeconds: 600, MaxRunSeconds: 60,
	})
	var task domain.Task
	if err != nil || json.Unmarshal(raw, &task) != nil {
		t.Fatal("create task", err)
	}
	if _, err = s.TaskAction(ctx, owner, "approve", task.ID, "approve", domain.VersionRequest{ExpectedVersion: task.Version}); err != nil {
		t.Fatal(err)
	}
	node, err := s.Authenticate(ctx, f.node.Token)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = s.Claim(ctx, node, "claim", dshLinkClaim(), strings.Repeat("a", 40))
	var assignment domain.Assignment
	if err != nil || json.Unmarshal(raw, &assignment) != nil || assignment.Run.ID == "" {
		t.Fatalf("claim: %s %v", raw, err)
	}
	return owner, assignment
}

func dshLinkClaim() domain.ClaimRequest {
	return domain.ClaimRequest{
		AssignmentContextVersion: domain.AssignmentContextVersion,
		ProgressVersion:          domain.ProgressVersion,
		ExecutionIntentVersion:   domain.ExecutionIntentVersion,
		Capabilities:             []domain.Capability{{Tool: "dsh", Protocol: "acp", Available: true, Structured: true, Cancel: true}},
	}
}

func postDSHLinkWithKey(t *testing.T, f *boundaryFixture, taskID, key string, scope domain.DSHBindingLinkRequest, status int) string {
	t.Helper()
	data, err := json.Marshal(scope)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/v1/tasks/"+taskID+"/dsh-binding-link", strings.NewReader(string(data)))
	r.Host = "127.0.0.1:8080"
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Authorization", "Bearer "+f.owner)
	r.Header.Set("Idempotency-Key", key)
	w := httptest.NewRecorder()
	f.server.AdminHandler().ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("mapping request: got %d want %d: %s", w.Code, status, w.Body.String())
	}
	return w.Body.String()
}

func TestDSHBindingLinkHTTP(t *testing.T) {
	f := newBoundaryFixture(t)
	owner, assignment := claimDSHLinkFixture(t, f)
	s := f.server.Service
	other := f.register(t, "Other node")
	path := "/api/v1/tasks/" + assignment.Task.ID + "/dsh-binding-link"
	ownerRead := "/api/v1/dsh-binding-links/" + assignment.Run.ID
	nodeRead := "/api/v1/runs/" + assignment.Run.ID + "/dsh-binding-link"
	scope := domain.DSHBindingLinkRequest{
		RunID: assignment.Run.ID, NodeID: assignment.Run.NodeID, RunGeneration: assignment.Run.Generation,
		TaskVersion: assignment.Task.Version, RunVersion: assignment.Run.Version,
		BindingID: "session_" + strings.Repeat("b", 32), BindingGeneration: 1, BindingVersion: 6,
	}
	call := func(handler http.Handler, method, path, token string, body any, status int) string {
		t.Helper()
		var raw string
		if body != nil {
			data, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			raw = string(data)
		}
		w := boundaryRequest(handler, method, path, token, raw)
		if w.Code != status {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}
	admin, runners := f.server.AdminHandler(), f.server.RunnerHandler()
	snapshot := func() domain.Snapshot {
		t.Helper()
		state, err := s.Snapshot(t.Context(), owner)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	call(admin, "POST", path, f.owner, scope, 409)
	call(admin, "GET", ownerRead, f.owner, nil, 404)
	call(runners, "POST", "/api/v1/runs/"+scope.RunID+"/complete", f.node.Token, domain.CompleteRequest{
		Generation: scope.RunGeneration, Status: "stopped", Quiescent: true, IntentStatus: "blocked",
	}, 200)
	before := snapshot()
	scope.TaskVersion, scope.RunVersion = before.Tasks[0].Version, before.Runs[0].Version
	if before.Tasks[0].CurrentRunID != "" || before.Tasks[0].HoldReason != "human_decision" {
		t.Fatalf("fixture did not settle the old lease: %+v", before.Tasks[0])
	}
	bad := scope
	bad.NodeID = other.NodeID
	call(admin, "POST", path, f.owner, bad, 409)
	bad = scope
	bad.RunGeneration++
	call(admin, "POST", path, f.owner, bad, 409)
	bad = scope
	bad.TaskVersion--
	call(admin, "POST", path, f.owner, bad, 409)
	call(admin, "POST", path, f.node.Token, scope, 403)
	call(runners, "POST", path, f.owner, scope, 404)
	call(admin, "GET", ownerRead, f.owner, nil, 404)
	record := postDSHLinkWithKey(t, f, assignment.Task.ID, "link", scope, 200)
	var parsed domain.DSHBindingLink
	if err := json.Unmarshal([]byte(record), &parsed); err != nil || parsed.Status != "pending_runner_evidence" ||
		parsed.TaskID != assignment.Task.ID || parsed.Scope != scope {
		t.Fatalf("wrong pending mapping: %s (%v)", record, err)
	}
	if repeat := call(admin, "POST", path, f.owner, scope, 200); repeat != record {
		t.Fatal("repeating request did not read back the same mapping")
	}
	if repeat := postDSHLinkWithKey(t, f, assignment.Task.ID, "link", scope, 200); repeat != record {
		t.Fatal("replaying the request did not read back the same mapping")
	}
	bad = scope
	bad.BindingGeneration++
	call(admin, "POST", path, f.owner, bad, 409)
	bad = scope
	bad.BindingVersion++
	call(admin, "POST", path, f.owner, bad, 409)
	for _, found := range []string{
		call(admin, "GET", ownerRead, f.owner, nil, 200),
		call(runners, "GET", nodeRead, f.node.Token, nil, 200),
	} {
		if found != record {
			t.Fatalf("unexpected readback: %s", found)
		}
	}
	call(runners, "GET", nodeRead, other.Token, nil, 404)
	call(runners, "GET", nodeRead, f.owner, nil, 403)
	call(admin, "GET", nodeRead, f.node.Token, nil, 404)
	after := snapshot()
	if len(after.Events) != len(before.Events)+1 {
		t.Fatal("expected exactly one audit event")
	}
	after.Events, before.Events = nil, nil
	if !reflect.DeepEqual(before, after) {
		t.Fatal("a mapping changed execution, budget, authorization or other project state")
	}

	db, err := store.Open(filepath.Join(s.Dir, "coordica.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cold := (&Server{Service: app.New(db, s.Dir)}).RunnerHandler()
	if found := call(cold, "GET", nodeRead, f.node.Token, nil, 200); found != record {
		t.Fatal("reopened database returned a different mapping")
	}
	call(admin, "POST", "/api/v1/nodes/"+scope.NodeID+"/revoke", f.owner, nil, 200)
	postDSHLinkWithKey(t, f, assignment.Task.ID, "link", scope, 403)
	call(admin, "GET", ownerRead, f.owner, nil, 403)
	call(cold, "GET", nodeRead, f.node.Token, nil, 401)
}

func TestDSHBindingLinkRejectsUnknownStopReceipt(t *testing.T) {
	f := newBoundaryFixture(t)
	owner, assignment := claimDSHLinkFixture(t, f)
	s := f.server.Service
	node, err := s.Authenticate(t.Context(), f.node.Token)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	_, err = s.Complete(ctx, node, "unknown-stop", assignment.Run.ID, domain.CompleteRequest{
		Generation: assignment.Run.Generation, Status: "stopped", Quiescent: false, IntentStatus: "blocked",
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := s.Snapshot(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	scope := domain.DSHBindingLinkRequest{
		RunID: assignment.Run.ID, NodeID: node.ID, RunGeneration: assignment.Run.Generation,
		TaskVersion: state.Tasks[0].Version, RunVersion: state.Runs[0].Version,
		BindingID: "session_" + strings.Repeat("a", 32), BindingVersion: 6, BindingGeneration: 1,
	}
	body, _ := json.Marshal(scope)
	w := boundaryRequest(f.server.AdminHandler(), "POST", "/api/v1/tasks/"+assignment.Task.ID+"/dsh-binding-link", f.owner, string(body))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "已确认停止") {
		t.Fatalf("unknown receipt admitted: %d %s", w.Code, w.Body.String())
	}
}

func TestDSHBindingLinkRejectsReplayAfterNewAssignment(t *testing.T) {
	f := newBoundaryFixture(t)
	owner, original := claimDSHLinkFixture(t, f)
	s := f.server.Service
	ctx := t.Context()
	node, err := s.Authenticate(ctx, f.node.Token)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Complete(ctx, node, "stop", original.Run.ID, domain.CompleteRequest{
		Generation: original.Run.Generation, Status: "stopped", Quiescent: true, IntentStatus: "blocked",
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := s.Snapshot(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	task, run := state.Tasks[0], state.Runs[0]
	scope := domain.DSHBindingLinkRequest{
		RunID: run.ID, NodeID: run.NodeID, RunGeneration: run.Generation,
		TaskVersion: task.Version, RunVersion: run.Version,
		BindingID: "session_" + strings.Repeat("b", 32), BindingGeneration: 1, BindingVersion: 6,
	}
	postDSHLinkWithKey(t, f, task.ID, "link", scope, 200)
	other := f.register(t, "Replacement node")
	replacement, err := s.Authenticate(ctx, other.Token)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.TaskAction(ctx, owner, "legacy-resume", task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.Claim(ctx, replacement, "replacement", dshLinkClaim(), strings.Repeat("a", 40))
	var next domain.Assignment
	if err != nil || json.Unmarshal(raw, &next) != nil || next.Run.NodeID != replacement.NodeID ||
		next.Run.ID == run.ID || next.Run.Generation != run.Generation+1 {
		t.Fatalf("replacement not assigned: %s %v", raw, err)
	}
	postDSHLinkWithKey(t, f, task.ID, "link", scope, 409)
	scope.TaskVersion = next.Task.Version
	if body := postDSHLinkWithKey(t, f, task.ID, "fresh-key", scope, 409); !strings.Contains(body, "stale_run") {
		t.Fatalf("old Run accepted at new task version: %s", body)
	}
}
