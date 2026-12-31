package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestTaskScopeStructuredHTTPDiagnosticsAndPausedApproval(t *testing.T) {
	b := newPreparationBridge(t)
	f := b.fixture
	seedHTTPBaseline(t, f.server.Service)
	h := f.server.AdminHandler()
	owner := app.Actor{ID: "owner", Role: "owner"}
	svc := f.server.Service
	ctx := t.Context()
	p, _ := svc.Project(ctx)
	if _, err := svc.ProjectAction(ctx, owner, "scope-test-pause", "pause", domain.VersionRequest{ExpectedVersion: p.Version}); err != nil {
		t.Fatal(err)
	}
	legacy := domain.Task{ID: "legacy-scope", Version: 1, State: "draft", Title: "Legacy draft", Description: "Fixture", Acceptance: "Fixture", Tool: "codex", AuthorizationVersion: 1, AllowedPaths: []string{"src/**", "tests/widget*.test.ts"}}
	if err := svc.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("task", legacy.ID, legacy) }); err != nil {
		t.Fatal(err)
	}
	assertIssue := func(wBody []byte, status int, category, path string) {
		t.Helper()
		var p domain.Problem
		if status != http.StatusConflict || json.Unmarshal(wBody, &p) != nil || p.Code != "scope" || p.ScopeIssue == nil || p.ScopeIssue.Category != category || p.ScopeIssue.Line != 2 || p.ScopeIssue.Path != path {
			t.Fatal(status, string(wBody))
		}
	}
	for _, path := range []string{"tests/widget*.test.ts", "tests/*/widget.test.ts", ".github/workflows/ci.yml"} {
		legacy.AllowedPaths[1] = path
		raw, _ := json.Marshal(legacy)
		w := boundaryRequest(h, "POST", "/api/v1/tasks", f.owner, string(raw))
		category := "syntax"
		if path == ".github/workflows/ci.yml" {
			category = "protected"
		}
		assertIssue(w.Body.Bytes(), w.Code, category, path)
		scope, _ := json.Marshal(domain.ScopeRequest{ExpectedVersion: 1, AllowedPaths: legacy.AllowedPaths, Reason: "fixture"})
		w = boundaryRequest(h, "POST", "/api/v1/tasks/legacy-scope/scope", f.owner, string(scope))
		assertIssue(w.Body.Bytes(), w.Code, category, path)
	}
	w := boundaryRequest(h, "POST", "/api/v1/tasks/legacy-scope/approve", f.owner, `{"expected_version":1}`)
	assertIssue(w.Body.Bytes(), w.Code, "syntax", "tests/widget*.test.ts")
	w = boundaryRequest(h, "GET", "/api/v1/state", f.owner, "")
	var snapshot domain.Snapshot
	if json.Unmarshal(w.Body.Bytes(), &snapshot) != nil || snapshot.TaskScopeIssues[legacy.ID].Line != 2 || len(snapshot.Runs) != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = boundaryRequest(h, "POST", "/api/v1/tasks/legacy-scope/scope", f.owner, `{"expected_version":1,"allowed_paths":["src/**","tests/widget.test.ts"],"reason":"explicit file"}`)
	var fixed domain.Task
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &fixed) != nil || fixed.State != "draft" || fixed.ApprovedVersion != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = boundaryRequest(h, "POST", "/api/v1/tasks/legacy-scope/approve", f.owner, `{"expected_version":2}`)
	var approved domain.Task
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &approved) != nil || approved.State != "ready" || approved.ApprovedVersion == 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = boundaryRequest(h, "GET", "/api/v1/state", f.owner, "")
	snapshot = domain.Snapshot{}
	if json.Unmarshal(w.Body.Bytes(), &snapshot) != nil || !snapshot.Project.Paused || len(snapshot.Runs) != 0 || len(snapshot.TaskScopeIssues) != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
}
