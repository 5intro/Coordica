package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"coordica/internal/domain"
)

func TestLeaderTaskApprovalHTTPOwnerSwitchExactWire(t *testing.T) {
	f := newBoundaryFixture(t)
	admin, runner := f.server.AdminHandler(), f.server.RunnerHandler()
	state := boundaryRequest(admin, "GET", "/api/v1/state", f.owner, "")
	var snapshot domain.Snapshot
	if state.Code != 200 || json.Unmarshal(state.Body.Bytes(), &snapshot) != nil {
		t.Fatal("owner state unavailable")
	}
	var wire map[string]json.RawMessage
	if json.Unmarshal(state.Body.Bytes(), &wire) != nil {
		t.Fatal("invalid wire")
	}
	var settings map[string]json.RawMessage
	if json.Unmarshal(wire["automation"], &settings) != nil || string(settings["auto_approve_tasks"]) != "false" {
		t.Fatal("default-off switch not explicit on wire")
	}
	const route = "/api/v1/system/automation/task-approval"
	body := fmt.Sprintf(`{"expected_version":%d,"enabled":true}`, snapshot.Automation.Version)
	if w := boundaryRequest(runner, "POST", route, f.owner, body); w.Code != http.StatusNotFound {
		t.Fatal("remote Owner route exposed", w.Code)
	}
	if w := boundaryRequest(admin, "POST", route, f.node.Token, body); w.Code != http.StatusForbidden {
		t.Fatal("node can change approval", w.Code)
	}
	w := boundaryRequest(admin, "POST", route, f.owner, body)
	var changed domain.AutomationSettings
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &changed) != nil || !changed.AutoApproveTasks || changed.Version != snapshot.Automation.Version+1 {
		t.Fatal("Owner toggle rejected", w.Code, w.Body.String())
	}
	if w = boundaryRequest(admin, "POST", route, f.owner, body); w.Code != http.StatusConflict {
		t.Fatal("stale version accepted", w.Code)
	}
}
