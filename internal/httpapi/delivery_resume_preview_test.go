package httpapi

import (
	"net/http"
	"testing"
)

func TestDeliveryResumePreviewOwnerOnlyExactWire(t *testing.T) {
	f := newBoundaryFixture(t)
	admin, runner := f.server.AdminHandler(), f.server.RunnerHandler()
	const route = "/api/v1/tasks/unknown/delivery-resume-preview"
	const payload = `{"expected_version":1,"source_run_id":"run-fixture","expected_head":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","reason":""}`
	if w := boundaryRequest(runner, "POST", route, f.owner, payload); w.Code != http.StatusNotFound {
		t.Fatal("remote listener exposed Owner preview", w.Code)
	}
	if w := boundaryRequest(admin, "POST", route, f.node.Token, payload); w.Code != http.StatusForbidden {
		t.Fatal("node preview unexpectedly allowed", w.Code)
	}
	if w := boundaryRequest(admin, "POST", route, f.owner, payload); w.Code != http.StatusNotFound {
		t.Fatal("unknown task preview unexpectedly accepted", w.Code, w.Body.String())
	}
	if w := boundaryRequest(admin, "POST", route, f.owner, `{"expected_version":1,"source_run_id":"run-fixture","expected_head":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","reason":"","node_override":"other"}`); w.Code != http.StatusBadRequest {
		t.Fatal("extra field accepted", w.Code, w.Body.String())
	}
}
