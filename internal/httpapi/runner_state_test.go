package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"coordica/internal/apiclient"
	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestRunnerStateNegotiatesConfirmedAssignmentsWithP2(t *testing.T) {
	f := newBoundaryFixture(t)
	active := f.runningAssignment(t)
	other := f.register(t, "another-runner")
	ctx := t.Context()
	share := domain.WorkShare{ID: "share", NodeID: f.node.NodeID, Confirmed: true}
	task := domain.Task{ID: "pending", WorkShareID: share.ID, Title: "Pending", State: "ready", ApprovedVersion: 1, Tool: "absent"}
	if err := f.server.Service.DB.Update(ctx, func(tx *store.Tx) error {
		if err := tx.Put("work_share", share.ID, share); err != nil {
			return err
		}
		return tx.Put("task", task.ID, task)
	}); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/runner/state"
	handler := f.server.RunnerHandler()
	legacy := boundaryRequest(handler, http.MethodGet, path, f.node.Token, "")
	var old domain.NodeSnapshot
	if legacy.Code != http.StatusOK || json.Unmarshal(legacy.Body.Bytes(), &old) != nil ||
		len(old.AssignedTaskIDs) != 0 || len(old.Tasks) != 1 || old.Tasks[0].ID != active.Task.ID || len(old.Runs) != 1 {
		t.Fatal("P2 must receive only tasks backed by its own Runs")
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	read := func(token string) domain.NodeSnapshot {
		t.Helper()
		client, err := apiclient.New(server.URL, token, "")
		if err != nil {
			t.Fatal(err)
		}
		defer client.CloseIdleConnections()
		raw, err := client.Do(ctx, http.MethodGet, path, "", nil)
		var state domain.NodeSnapshot
		if err != nil || json.Unmarshal(raw, &state) != nil {
			t.Fatal("state read failed", err)
		}
		return state
	}
	own := read(f.node.Token)
	if len(own.AssignedTaskIDs) != 1 || own.AssignedTaskIDs[0] != task.ID || len(own.Tasks) != 2 {
		t.Fatal("missing confirmed task")
	}
	for _, item := range own.Tasks {
		if item.ID == task.ID && (item.AssignedNodeID != f.node.NodeID || item.DispatchWaitReason == "") {
			t.Fatal("missing bound node or wait reason")
		}
	}
	if foreign := read(other.Token); len(foreign.Tasks) != 0 || len(foreign.AssignedTaskIDs) != 0 {
		t.Fatal("capability header widened scope")
	}
	share.NodeID = other.NodeID
	if err := f.server.Service.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("work_share", share.ID, share) }); err != nil {
		t.Fatal(err)
	}
	if after := read(f.node.Token); len(after.Tasks) != 1 || after.Tasks[0].ID != active.Task.ID || len(after.AssignedTaskIDs) != 0 {
		t.Fatal("former node retained an unclaimed assignment")
	}
}
