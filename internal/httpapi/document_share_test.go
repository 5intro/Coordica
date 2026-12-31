package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestRunnerDocumentShareHTTPBoundIdentityAndRevocation(t *testing.T) {
	f := newBoundaryFixture(t)
	assignment := f.runningAssignment(t)
	other := f.register(t, "same-name-test")
	ctx := t.Context()
	doc := domain.DocumentProposal{ID: "doc_scoped", ProjectID: assignment.Project.ID, Version: 1, State: "pending", Title: "accepted test document", Body: "SHARED_VERSION_BODY",
		Source: domain.InitializationRequirementSource{ID: "private_source_id"}, Reason: "PRIVATE_REVIEW_REASON"}
	normalized, _ := json.Marshal(doc)
	doc.Digest = app.Hash(string(normalized))
	doc.Version, doc.State, doc.Decision = 2, "accepted", &domain.DocumentProposalDecision{Action: "accept", DocumentVersion: 1}
	if err := f.server.Service.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("document_proposal", doc.ID, doc) }); err != nil {
		t.Fatal(err)
	}
	admin, runner := f.server.AdminHandler(), f.server.RunnerHandler()
	path := "/api/v1/documents/proposals/share"
	state := "/api/v1/runner/state"
	in := domain.DocumentShareRequest{ProjectID: doc.ProjectID, DocumentID: doc.ID, DocumentVersion: 1, Digest: doc.Digest, NodeID: f.node.NodeID, Action: "grant"}
	body := func() string { b, _ := json.Marshal(in); return string(b) }
	checkState := func(token string, want bool) {
		t.Helper()
		w := boundaryRequest(runner, "GET", state, token, "")
		if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "SHARED_VERSION_BODY") != want ||
			strings.Contains(w.Body.String(), "PRIVATE_REVIEW_REASON") || strings.Contains(w.Body.String(), "private_source_id") {
			t.Fatalf("bad scoped read: status %d, want shared %v", w.Code, want)
		}
	}
	checkState(f.node.Token, false)
	checkState(other.Token, false)
	if w := boundaryRequest(admin, "POST", path, f.node.Token, body()); w.Code != http.StatusForbidden {
		t.Fatal("node shared doc", w.Code)
	}
	if w := boundaryRequest(runner, "POST", path, f.owner, body()); w.Code != http.StatusNotFound {
		t.Fatal("runner listener exposed share", w.Code)
	}
	in.Digest = strings.Repeat("0", 64)
	if w := boundaryRequest(admin, "POST", path, f.owner, body()); w.Code != http.StatusConflict {
		t.Fatal("wrong version accepted", w.Code)
	}
	in.Digest = doc.Digest
	if w := boundaryRequest(admin, "POST", path, f.owner, body()); w.Code != http.StatusOK {
		t.Fatal("grant failed", w.Code, w.Body.String())
	}
	checkState(f.node.Token, true)
	checkState(other.Token, false)
	link := `{"title":"proposal","body":"test","related_task_id":"` + assignment.Task.ID + `"}`
	if w := boundaryRequest(runner, "POST", "/api/v1/runner/requirements", other.Token, link); w.Code != http.StatusForbidden {
		t.Fatal("foreign task link", w.Code)
	}
	if w := boundaryRequest(runner, "POST", "/api/v1/runner/requirements", f.node.Token, link); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), assignment.Task.ID) {
		t.Fatal("own task link", w.Code)
	}
	in.Action, in.ExpectedVersion = "revoke", 1
	if w := boundaryRequest(admin, "POST", path, f.owner, body()); w.Code != http.StatusOK {
		t.Fatal("revoke failed", w.Code, w.Body.String())
	}
	checkState(f.node.Token, false)
	in.Action, in.ExpectedVersion = "grant", 0
	if w := boundaryRequest(admin, "POST", path, f.owner, body()); w.Code != http.StatusConflict {
		t.Fatal("stale grant succeeded", w.Code)
	}
	checkState(f.node.Token, false)
	var ownerState domain.Snapshot
	w := boundaryRequest(admin, "GET", "/api/v1/state", f.owner, "")
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &ownerState) != nil || ownerState.Initialization == nil {
		t.Fatal("no confirmed fixture baseline")
	}
	init := ownerState.Initialization
	in = domain.DocumentShareRequest{ProjectID: doc.ProjectID, DocumentID: "baseline", DocumentVersion: init.ApprovedVersion, Digest: init.ApprovedDigest, NodeID: f.node.NodeID, Action: "grant"}
	if w := boundaryRequest(admin, "POST", path, f.owner, body()); w.Code != http.StatusOK {
		t.Fatal("baseline grant failed", w.Code, w.Body.String())
	}
	w = boundaryRequest(runner, "GET", state, f.node.Token, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "已确认项目约定") {
		t.Fatal("baseline missing", w.Code)
	}
	w = boundaryRequest(runner, "GET", state, other.Token, "")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "已确认项目约定") {
		t.Fatal("baseline leaked", w.Code)
	}
	in.Action, in.ExpectedVersion = "revoke", 1
	if w := boundaryRequest(admin, "POST", path, f.owner, body()); w.Code != http.StatusOK {
		t.Fatal("baseline revoke failed", w.Code)
	}
	w = boundaryRequest(runner, "GET", state, f.node.Token, "")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "已确认项目约定") {
		t.Fatal("baseline revoke ineffective", w.Code)
	}
}
