package httpapi

import (
	"coordica/internal/domain"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestNodeTestsHTTPListenerAndOwnership(t *testing.T) {
	f := newBoundaryFixture(t)
	own := f.runningAssignment(t)
	other := f.register(t, "Same node name")
	runner, admin := f.server.RunnerHandler(), f.server.AdminHandler()
	nodeRoute := "/api/v1/runner/tests"
	historyRoute := "/api/v1/runner/test-executions"
	ownerRoute := "/api/v1/nodes/" + f.node.NodeID + "/tests/permission"
	for _, x := range []struct {
		h                   http.Handler
		method, path, token string
		want                int
	}{
		{runner, "GET", ownerRoute, f.owner, 404},
		{admin, "GET", nodeRoute, f.node.Token, 404},
		{runner, "GET", nodeRoute, f.owner, 403},
		{runner, "GET", historyRoute, f.owner, 403},
		{admin, "GET", historyRoute, f.node.Token, 404},
		{runner, "POST", historyRoute, f.node.Token, 404},
		{runner, "GET", historyRoute + "/invalid", f.node.Token, 400},
		{runner, "GET", historyRoute + "?node_id=foreign", f.node.Token, 400},
		{admin, "POST", ownerRoute, f.node.Token, 403},
	} {
		if w := boundaryRequest(x.h, x.method, x.path, x.token, "{}"); w.Code != x.want {
			t.Fatalf("%s %s => %d want %d", x.method, x.path, w.Code, x.want)
		}
	}

	history := boundaryRequest(runner, "GET", historyRoute, other.Token, "")
	var hp domain.NodeTestExecutionsPage
	if history.Code != 200 || json.Unmarshal(history.Body.Bytes(), &hp) != nil || hp.Permission.NodeID != other.NodeID || !hp.Permission.Enabled || len(hp.Executions) != 0 || hp.NextCursor != "" {
		t.Fatal(history.Code, history.Body.String())
	}
	in := fmt.Sprintf(`{"expected_version":0,"permission_version":0,"test":{"id":"x","task_id":%q,"name":"Private","description":"","procedure":"test","expected_result":"pass","enabled":true}}`, own.Task.ID)
	if w := boundaryRequest(runner, "POST", nodeRoute, f.node.Token, in); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	w := boundaryRequest(runner, "GET", nodeRoute, other.Token, "")
	var out domain.NodeTestsSnapshot
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Tests) != 0 || !out.Permission.Enabled || out.Permission.Version != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = boundaryRequest(admin, "GET", "/api/v1/nodes/"+f.node.NodeID+"/tests", f.owner, "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Tests) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
}
