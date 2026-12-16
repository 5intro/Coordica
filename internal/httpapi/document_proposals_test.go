package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"coordica/internal/domain"
)

const documentProposalsPath = "/api/v1/documents/proposals"

func TestDocumentProposalsHTTPRequiresLocalOwner(t *testing.T) {
	b := newPreparationBridge(t)
	f := b.fixture
	admin, remote := f.server.AdminHandler(), f.server.RunnerHandler()
	changed := f.server.Service.DB.Changes()
	for _, endpoint := range []struct{ method, path string }{
		{"GET", documentProposalsPath}, {"POST", documentProposalsPath + "/decide"}, {"POST", documentProposalsPath + "/generate"},
	} {
		for _, tc := range []struct {
			handler http.Handler
			token   string
			want    int
		}{
			{admin, "", http.StatusUnauthorized},
			{admin, f.node.Token, http.StatusForbidden},
			{admin, b.chat.Token, http.StatusForbidden},
			{remote, f.owner, http.StatusNotFound},
			{remote, f.node.Token, http.StatusNotFound},
		} {
			w := boundaryRequest(tc.handler, endpoint.method, endpoint.path, tc.token, "")
			if w.Code != tc.want {
				t.Fatalf("%s %s: got %d, want %d", endpoint.method, endpoint.path, w.Code, tc.want)
			}
		}
	}
	for _, handler := range []http.Handler{admin, f.server.Handler()} {
		w := boundaryRequest(handler, "GET", documentProposalsPath, f.owner, "")
		var page domain.DocumentProposals
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" ||
			json.Unmarshal(w.Body.Bytes(), &page) != nil || page.ProjectID != "project" ||
			page.DocumentVersion != 0 || page.Proposals == nil || len(page.Proposals) != 0 {
			t.Fatalf("unexpected document proposal list: %d %s", w.Code, w.Body.String())
		}
	}
	if w := boundaryRequest(admin, "GET", documentProposalsPath+"?project_id=other", f.owner, ""); w.Code != http.StatusBadRequest {
		t.Fatal("list accepted project selection", w.Code)
	}
	if w := boundaryRequest(admin, "GET", documentProposalsPath, f.owner, `{"project_id":"other"}`); w.Code != http.StatusBadRequest {
		t.Fatal("list accepted extra body", w.Code)
	}
	if w := boundaryRequest(admin, "POST", documentProposalsPath, f.owner, `{"body":"new text"}`); w.Code != http.StatusNotFound {
		t.Fatal("unexpected console proposal creation route", w.Code)
	}
	select {
	case <-changed:
		t.Fatal("reading or rejecting a proposal changed persisted state")
	default:
	}
}

func TestDocumentProposalGenerationHTTPRequiresExactInput(t *testing.T) {
	b := newPreparationBridge(t)
	f := b.fixture
	admin := f.server.AdminHandler()
	owner := recorderScopeCaller{admin, f.owner}
	raw, err := owner.Do(t.Context(), "POST", "/api/v1/requirements", "doc-source", domain.Requirement{Title: "书签", Body: "保存阅读位置"})
	var req domain.Requirement
	if err != nil || json.Unmarshal(raw, &req) != nil || req.ID == "" {
		t.Fatal("create source requirement", err)
	}
	query := domain.WorkContextQuery{Anchor: domain.WorkAnchor{Kind: "requirement", ID: req.ID}, Limit: 1}
	raw, err = owner.Do(t.Context(), "POST", "/api/v1/work/context", "", query)
	var view domain.WorkContext
	if err != nil || json.Unmarshal(raw, &view) != nil || !view.Current.Available || view.Current.Reference.Revision != 1 {
		t.Fatal("read current reference", err)
	}
	changed := f.server.Service.DB.Changes()
	const path = documentProposalsPath + "/generate"
	in := domain.DocumentGenerationRequest{
		ProjectID: "project", GoalVersion: 1, AuthorizationVersion: 1, AutomationVersion: 1,
		BaselineVersion: 1, BaselineDigest: strings.Repeat("a", 64), BaseDocumentVersion: 0, Source: view.Current.Reference,
	}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	for name, invalid := range map[string]string{
		"tool":              `{"tool":"codex",` + body[1:],
		"duplicate version": `{"goal_version":1,` + body[1:],
		"aliased version":   `{"Goal_Version":1,` + body[1:],
		"missing zero":      strings.Replace(body, `"base_document_version":0,`, "", 1),
		"source body":       strings.Replace(body, `"source":{`, `"source":{"body":"replacement",`, 1),
		"source alias":      strings.Replace(body, `"source":{`, `"source":{"ID":"another",`, 1),
		"duplicate source":  strings.Replace(body, `"source":{`, `"source":{"revision":2,`, 1),
		"missing revision":  strings.Replace(body, `"revision":1,`, "", 1),
		"null revision":     strings.Replace(body, `"revision":1`, `"revision":null`, 1),
		"trailing value":    body + " {}",
	} {
		if w := boundaryRequest(admin, "POST", path, f.owner, invalid); w.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected invalid input, got %d", name, w.Code)
		}
	}
	if w := boundaryRequest(admin, "POST", path+"?source=other", f.owner, body); w.Code != http.StatusBadRequest {
		t.Fatal("accepted query fields", w.Code)
	}
	if _, err := owner.Do(t.Context(), "POST", path, "", in); err == nil || !strings.Contains(err.Error(), "Idempotency-Key") {
		t.Fatal("missing generation idempotency key", err)
	}
	other := strings.Replace(body, `"project_id":"project"`, `"project_id":"other"`, 1)
	if w := boundaryRequest(admin, "POST", path, f.owner, other); w.Code != http.StatusConflict {
		t.Fatal("wrong project did not reach application check", w.Code, w.Body.String())
	}
	select {
	case <-changed:
		t.Fatal("rejected generation changed persisted state")
	default:
	}
	assertPreparationPaused(t, b)
}

func TestDocumentProposalDecisionHTTPStrictInput(t *testing.T) {
	b := newPreparationBridge(t)
	f := b.fixture
	admin := f.server.AdminHandler()
	changed := f.server.Service.DB.Changes()
	const path = documentProposalsPath + "/decide"
	in := domain.DocumentProposalDecisionRequest{ProjectID: "project", ProposalID: "doc_" + strings.Repeat("b", 64),
		ExpectedVersion: 1, Digest: strings.Repeat("a", 64), Action: "return"}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	for _, extra := range []string{`"body":"replacement"`, `"actor_id":"someone"`, `"action":"accept"`, `"Action":"accept"`} {
		if w := boundaryRequest(admin, "POST", path, f.owner, "{"+extra+","+body[1:]); w.Code != http.StatusBadRequest {
			t.Fatalf("accepted extra field %s: %d", extra, w.Code)
		}
	}
	for _, invalid := range []string{
		"null", body + " {}", strings.Replace(body, `"expected_version":1,`, "", 1),
		strings.Replace(body, `"expected_version":1`, `"expected_version":null`, 1),
		strings.Replace(body, `"expected_version":1`, `"expected_version":"1"`, 1),
		strings.Replace(body, `"proposal_id"`, `"Proposal_ID"`, 1), body + strings.Repeat(" ", 64<<10),
	} {
		if w := boundaryRequest(admin, "POST", path, f.owner, invalid); w.Code != http.StatusBadRequest {
			t.Fatal("accepted malformed decision", w.Code)
		}
	}
	if w := boundaryRequest(admin, "POST", path+"?action=accept", f.owner, body); w.Code != http.StatusBadRequest {
		t.Fatal("accepted decision via query", w.Code)
	}
	if _, err := (recorderScopeCaller{admin, f.owner}).Do(t.Context(), "POST", path, "", in); err == nil || !strings.Contains(err.Error(), "invalid_input") {
		t.Fatal("decision without idempotency key", err)
	}
	other := strings.Replace(body, `"project_id":"project"`, `"project_id":"other"`, 1)
	if w := boundaryRequest(admin, "POST", path, f.owner, other); w.Code != http.StatusConflict {
		t.Fatal("wrong project did not fail the application check", w.Code)
	}
	if w := boundaryRequest(admin, "POST", path, f.owner, body); w.Code != http.StatusNotFound {
		t.Fatal("unknown proposal must reach application lookup", w.Code, w.Body.String())
	}
	select {
	case <-changed:
		t.Fatal("rejected decision changed persisted state")
	default:
	}
	assertPreparationPaused(t, b)
}
