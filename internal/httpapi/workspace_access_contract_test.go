package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"coordica/internal/apiclient"
	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/nodeconsole"
	"coordica/internal/store"
)

// Decode the wire contract independently of Go types so this test cannot pass
// merely because both client and server share the same incorrect implementation.
type workspaceAccessContract struct {
	Role         string   `json:"role"`
	ProjectID    string   `json:"project_id"`
	NodeID       string   `json:"node_id"`
	Capabilities []string `json:"capabilities"`
}

var nodeWorkspaceCapabilities = []string{"read_assigned_tasks", "read_own_runs", "read_own_requirements",
	"read_own_receipts", "read_shared_documents", "read_own_capabilities", "submit_requirement"}

func accessContract(t *testing.T, raw []byte) (workspaceAccessContract, map[string]json.RawMessage) {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal("invalid workspace response", err)
	}
	var access workspaceAccessContract
	if err := json.Unmarshal(fields["workspace_access"], &access); err != nil {
		t.Fatal("missing workspace_access wire descriptor", err)
	}
	return access, fields
}

func assertNodeWorkspaceContract(t *testing.T, raw []byte, projectID, nodeID string) {
	t.Helper()
	access, fields := accessContract(t, raw)
	got, want := slices.Clone(access.Capabilities), slices.Clone(nodeWorkspaceCapabilities)
	if projectID == "" {
		want = slices.DeleteFunc(want, func(capability string) bool { return capability == "submit_requirement" })
	} else if string(fields["node_tests_supported"]) == "true" {
		// Fresh paired/project nodes receive their own private test capability
		// by default; base role-only versions omit this support flag. This
		// adds no Owner test-policy permission and no foreign test visibility.
		want = append(want, "read_own_tests", "manage_own_tests")
	}
	slices.Sort(got)
	slices.Sort(want)
	if access.Role != "node" || access.ProjectID != projectID || access.NodeID != nodeID || !reflect.DeepEqual(got, want) {
		t.Fatalf("Runner workspace access changed: %+v", access)
	}
	for _, key := range []string{"project", "planning_document", "planning_runs", "leader_messages", "conversations", "decisions", "scope_requests", "blocks", "nodes", "events", "candidates", "initialization", "test_suites", "work_shares", "token", "owner_token"} {
		if _, ok := fields[key]; ok {
			t.Fatalf("Owner global data %q escaped restricted Runner projection", key)
		}
	}
	var node map[string]json.RawMessage
	if err := json.Unmarshal(fields["node"], &node); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"token_hash", "token", "credential", "secret"} {
		if _, ok := node[key]; ok {
			t.Fatalf("credential field %q exposed", key)
		}
	}
}

func assertOwnerWorkspaceContract(t *testing.T, raw []byte, projectID string) {
	t.Helper()
	access, _ := accessContract(t, raw)
	want := []string{"read_project", "manage_requirements", "manage_tasks", "manage_reviews", "manage_blocks", "manage_nodes", "manage_documents", "manage_tests", "manage_settings", "manage_leader", "pair_nodes"}
	got := slices.Clone(access.Capabilities)
	slices.Sort(got)
	slices.Sort(want)
	if access.Role != "owner" || access.ProjectID != projectID || access.NodeID != "" || !reflect.DeepEqual(got, want) {
		t.Fatalf("Owner workspace role missing or wrong: %+v", access)
	}
}

// Reused by the already-existing genuine direct TLS and relay transport
// experiment. Even a valid Owner credential cannot turn a remote Runner
// listener into an Owner console; new UI role metadata is not authority.
func verifyWorkspaceTransportAudience(t *testing.T, client *http.Client, origin, ownerToken, nodeToken, nodeID, projectID string, relayed bool) {
	t.Helper()
	read := func(method, path, token string, want int, modern bool) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, origin+path, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", app.ID("workspace_"))
		if modern {
			req.Header.Set("X-Coordica-Assigned-Tasks", "1")
		}
		res, err := client.Do(req)
		// Relay's real Runner transport has an additional route allowlist.
		// A prohibited request may be rejected before the Center listener;
		// never accept arbitrary transport failures as successful denial.
		if err != nil {
			if relayed && want == http.StatusNotFound &&
				strings.Contains(err.Error(), "request is outside the configured Runner transport") {
				return nil
			}
			t.Fatal(path, err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
		if err != nil || res.StatusCode != want {
			t.Fatalf("%s %s: status=%d want=%d err=%v", method, path, res.StatusCode, want, err)
		}
		return raw
	}
	for _, mode := range []bool{false, true} {
		raw := read("GET", "/api/v1/runner/state", nodeToken, 200, mode)
		assertNodeWorkspaceContract(t, raw, projectID, nodeID)
		var snapshot domain.NodeSnapshot
		if json.Unmarshal(raw, &snapshot) != nil || len(snapshot.AssignedTaskIDs) != 0 || len(snapshot.Tasks) != 0 || len(snapshot.Runs) != 0 {
			t.Fatal("unclaimed task contents escaped before any actual Run, legacy or modern")
		}
	}
	read("GET", "/api/v1/runner/state", ownerToken, 403, true)
	for _, endpoint := range []struct{ method, path string }{
		{"GET", "/api/v1/state"}, {"GET", "/api/v1/export"},
		{"GET", "/api/v1/leader/activity"}, {"GET", "/api/v1/leader/activity/stream"},
		{"GET", "/api/v1/local/info"}, {"GET", "/api/v1/local/update"},
		{"POST", "/api/v1/project/resume"}, {"POST", "/api/v1/tasks/foreign/approve"},
		{"POST", "/api/v1/documents/proposals/share"},
		{"POST", "/api/v1/local/update/install"},
	} {
		for _, token := range []string{ownerToken, nodeToken} {
			read(endpoint.method, endpoint.path, token, 404, true)
		}
	}
}

func TestUnifiedWorkspaceLocalProxyRetainsOwnerAndNodeBoundary(t *testing.T) {
	f := newBoundaryFixture(t)
	active := f.runningAssignment(t)
	other := f.register(t, "First node")
	admin := f.server.AdminHandler()
	owner := boundaryRequest(admin, "GET", "/api/v1/state", f.owner, "")
	if owner.Code != 200 {
		t.Fatal(owner.Code)
	}
	assertOwnerWorkspaceContract(t, owner.Body.Bytes(), active.Project.ID)
	for _, endpoint := range []struct{ method, path string }{
		{"GET", "/api/v1/state"}, {"GET", "/api/v1/leader/activity"}, {"GET", "/api/v1/leader/activity/stream"},
		{"POST", "/api/v1/project/resume"}, {"POST", "/api/v1/tasks/" + active.Task.ID + "/approve"},
	} {
		if res := boundaryRequest(admin, endpoint.method, endpoint.path, f.node.Token, "{}"); res.Code != 403 {
			t.Fatalf("node reached Owner API %s: %d", endpoint.path, res.Code)
		}
	}
	center := httptest.NewServer(f.server.RunnerHandler())
	defer center.Close()
	for _, node := range []domain.RegisterResponse{f.node, other} {
		client, err := apiclient.New(center.URL, node.Token, "")
		if err != nil {
			t.Fatal(err)
		}
		local := (&nodeconsole.Server{API: client, CenterURL: center.URL, UI: f.server.UI, ExpectedNodeID: node.NodeID}).Handler()
		w := boundaryRequest(local, "GET", "/api/v1/local/state", "", "")
		if w.Code != 200 {
			t.Fatal("Runner local state unavailable", w.Code)
		}
		assertNodeWorkspaceContract(t, w.Body.Bytes(), active.Project.ID, node.NodeID)
		var snapshot domain.NodeSnapshot
		if json.Unmarshal(w.Body.Bytes(), &snapshot) != nil {
			t.Fatal("invalid local state")
		}
		if node.NodeID == f.node.NodeID {
			if len(snapshot.Runs) != 1 || snapshot.Runs[0].ID != active.Run.ID {
				t.Fatal("local own run lost")
			}
		} else if len(snapshot.Runs) != 0 || len(snapshot.Tasks) != 0 {
			t.Fatal("same-name foreign node obtained work")
		}
		for _, route := range []string{"/api/v1/state", "/api/v1/leader/activity", "/api/v1/leader/activity/stream", "/api/v1/project/resume"} {
			w = boundaryRequest(local, "GET", route, f.owner, "")
			if w.Code != 404 {
				t.Fatal("local Runner became Owner proxy", route, w.Code)
			}
		}
		// A foreign browser origin cannot use the same local UI to submit
		// requests or obtain information using a Runner's authority.
		r := httptest.NewRequest("POST", "http://127.0.0.1:8081/api/v1/local/requirements", strings.NewReader(`{"title":"x","body":"y"}`))
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Origin", "https://foreign.invalid")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", "browser-origin")
		w = httptest.NewRecorder()
		local.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal("foreign browser origin accepted", w.Code)
		}
		info := boundaryRequest(local, "GET", "/api/v1/local/info", "", "")
		if info.Code != 200 || !strings.Contains(info.Body.String(), `"mode":"runner"`) {
			t.Fatal("local role bootstrap lost", info.Code)
		}
		client.CloseIdleConnections()
	}
	actor, err := f.server.Service.Authenticate(context.Background(), f.owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.server.Service.RevokeNode(t.Context(), actor, "workspace-revoke", other.NodeID); err != nil {
		t.Fatal(err)
	}
	client, err := apiclient.New(center.URL, other.Token, "")
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	local := (&nodeconsole.Server{API: client}).Handler()
	if w := boundaryRequest(local, "GET", "/api/v1/local/state", "", ""); w.Code == 200 {
		t.Fatal("revoked node received access descriptor")
	}
}

func TestUnifiedWorkspacePairedWithoutProjectHasNoSubmitAuthority(t *testing.T) {
	f := newBoundaryFixture(t)
	owner := boundaryRequest(f.server.AdminHandler(), "GET", "/api/v1/state", f.owner, "")
	if owner.Code != 200 {
		t.Fatal(owner.Code)
	}
	assertOwnerWorkspaceContract(t, owner.Body.Bytes(), "")
	runner := boundaryRequest(f.server.RunnerHandler(), "GET", "/api/v1/runner/state", f.node.Token, "")
	if runner.Code != 200 {
		t.Fatal(runner.Code)
	}
	assertNodeWorkspaceContract(t, runner.Body.Bytes(), "", f.node.NodeID)
}

func TestUnifiedWorkspaceFormerAssigneeCannotReadReassignedTaskBody(t *testing.T) {
	f := newBoundaryFixture(t)
	active := f.runningAssignment(t)
	other := f.register(t, "First node")
	ctx := t.Context()
	oldActor, err := f.server.Service.Authenticate(ctx, f.node.Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.server.Service.Complete(ctx, oldActor, "old-stopped", active.Run.ID, domain.CompleteRequest{Generation: active.Run.Generation, Status: "stopped", Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	// Simulate an explicit, already-stopped Owner handoff and later
	// revision; the former node's old Run receipt must not reveal the new
	// assignee's current private task text.
	marker := "SYNTHETIC_NEW_ASSIGNEE_PRIVATE_BODY"
	if err = f.server.Service.DB.Update(ctx, func(tx *store.Tx) error {
		var task domain.Task
		if err := tx.Get("task", active.Task.ID, &task); err != nil {
			return err
		}
		task.DevelopmentNodeID = other.NodeID
		task.Title, task.Description, task.Acceptance = marker, marker, marker
		task.AuthorizationVersion++
		task.Version++
		task.State, task.HoldReason, task.CurrentRunID = "ready", "", ""
		return tx.Put("task", task.ID, task)
	}); err != nil {
		t.Fatal(err)
	}
	read := func(node domain.RegisterResponse) []byte {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/v1/runner/state", nil)
		r.Header.Set("Authorization", "Bearer "+node.Token)
		r.Header.Set("X-Coordica-Assigned-Tasks", "1")
		w := httptest.NewRecorder()
		f.server.RunnerHandler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		assertNodeWorkspaceContract(t, w.Body.Bytes(), active.Project.ID, node.NodeID)
		return w.Body.Bytes()
	}
	former := read(f.node)
	if strings.Contains(string(former), marker) {
		t.Fatal("former assignee received another node's current task data")
	}
	var historical domain.NodeSnapshot
	if json.Unmarshal(former, &historical) != nil || len(historical.Runs) != 1 || historical.Runs[0].ID != active.Run.ID || historical.Runs[0].NodeID != f.node.NodeID {
		t.Fatal("former assignee lost own historical Run")
	}
	current := read(other)
	if strings.Contains(string(current), marker) {
		t.Fatal("unclaimed assignment disclosed its private current task")
	}
	newActor, err := f.server.Service.Authenticate(ctx, other.Token)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := f.server.Service.Claim(ctx, newActor, "new-node-claim", domain.ClaimRequest{
		ProgressVersion: domain.ProgressVersion, AssignmentContextVersion: domain.AssignmentContextVersion,
		Capabilities: []domain.Capability{{Tool: "codex", Available: true, Structured: true, Cancel: true, Review: true}},
	}, strings.Repeat("a", 40))
	var assignment *domain.Assignment
	if err != nil || json.Unmarshal(raw, &assignment) != nil || assignment == nil || assignment.Task.ID != active.Task.ID || assignment.Run.NodeID != other.NodeID {
		t.Fatal("current node could not claim exact task", err)
	}
	current = read(other)
	if !strings.Contains(string(current), marker) {
		t.Fatal("claimed current task was hidden from its responsible node")
	}
	if strings.Contains(string(read(f.node)), marker) {
		t.Fatal("former node obtained new claim's private data")
	}

}
