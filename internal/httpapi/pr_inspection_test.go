package httpapi

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestPRInspectionOwnerConsoleAndRunnerBoundary(t *testing.T) {
	dir := t.TempDir()
	db, e := store.Open(filepath.Join(dir, "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s := app.New(db, dir)
	path, e := s.Bootstrap(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	token := strings.TrimSpace(string(raw))
	nodeToken := "fixture-node-token"
	if e = db.Update(context.Background(), func(tx *store.Tx) error {
		if e := tx.Put("project", "project", domain.Project{ID: "project_1", RepositoryURL: "https://github.com/owner/repo", TargetBranch: "main"}); e != nil {
			return e
		}
		if e := tx.Put("node", "node_1", domain.Node{ID: "node_1"}); e != nil {
			return e
		}
		return tx.Put("credential", app.Hash(nodeToken), domain.Credential{ID: "node_1", NodeID: "node_1", Role: "node", Hash: app.Hash(nodeToken)})
	}); e != nil {
		t.Fatal(e)
	}
	work := &app.PRInspection{Service: s}
	server := &Server{Service: s, PRInspection: work}
	admin, runner := server.AdminHandler(), server.RunnerHandler()
	request := func(handler http.Handler, method, p, auth, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, p, bytes.NewBufferString(body))
		r.Host = "127.0.0.1:8080"
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Authorization", "Bearer "+auth)
		r.Header.Set("Idempotency-Key", "test-pr-settings")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, route := range []string{"/api/v1/pr-inspection", "/api/v1/pr-inspection/pr_1", "/api/v1/pr-inspection/pr_1/file?path=foo&head=bad&base=bad&version=1"} {
		if got := request(runner, "GET", route, token, ""); got.Code != 404 {
			t.Fatal("owner inspection exposed on runner listener", got.Code)
		}
		if got := request(admin, "GET", route, nodeToken, ""); got.Code != 403 {
			t.Fatal("node can access owner inspection", got.Code)
		}
	}
	materialRoute := "/api/v1/pr-inspection/pr_1/material"
	if got := request(runner, "POST", materialRoute, token, "{}"); got.Code != 404 {
		t.Fatal("owner material exposed on runner listener", got.Code)
	}
	if got := request(admin, "POST", materialRoute, nodeToken, "{}"); got.Code != 403 {
		t.Fatal("node can prepare owner material", got.Code)
	}
	if got := request(admin, "POST", materialRoute, token, "{}"); got.Code == 200 || got.Code == 404 {
		t.Fatal("invalid owner material route", got.Code)
	}

	if got := request(admin, "POST", "/api/v1/pr-inspection/settings", token, `{"expected_version":0,"enabled":true,"interval_seconds":60}`); got.Code != 200 {
		t.Fatal(got.Code, got.Body.String())
	}
	if got := request(admin, "GET", "/api/v1/pr-inspection", token, ""); got.Code != 200 || !strings.Contains(got.Body.String(), `"enabled":true`) {
		t.Fatal(got.Code, got.Body.String())
	}
}
