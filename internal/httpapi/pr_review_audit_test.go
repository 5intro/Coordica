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
	"time"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestPRReviewAuditOwnerRoutesNotExposedByRunner(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, e := store.Open(filepath.Join(dir, "audit.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s := app.New(db, dir)
	now := time.Now().UTC()
	s.Now = func() time.Time { return now }
	tokenPath, e := s.Bootstrap(ctx)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(tokenPath)
	if e != nil {
		t.Fatal(e)
	}
	token := strings.TrimSpace(string(raw))
	nodeToken := "synthetic-node-token"
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	if e = db.Update(ctx, func(tx *store.Tx) error {
		for _, v := range []struct {
			kind, id string
			value    any
		}{
			{"project", "project", domain.Project{ID: "p", RepositoryURL: "https://github.com/owner/repo", PolicyVersion: 2}},
			{"node", "node_1", domain.Node{ID: "node_1"}},
			{"credential", app.Hash(nodeToken), domain.Credential{ID: "node_1", NodeID: "node_1", Role: "node", Hash: app.Hash(nodeToken)}},
			{"pr_inspection_config", "p", domain.PRInspectionConfig{ProjectID: "p", Enabled: true, Repository: "owner/repo", RepositoryID: 42, IntervalSeconds: 60}},
			{"pr_inspection_card", "pr_a", domain.PRInspectionCard{ID: "pr_a", ProjectID: "p", Version: 1, Summary: domain.PRInspectionSummary{RepositoryID: 42, Number: 9, Head: head, Base: base, State: "open", AuthorID: 20}, LatestRound: &domain.PRInspectionRound{Source: "center", Head: head, Base: base, ObservedAt: now}}},
		} {
			if e := tx.Put(v.kind, v.id, v.value); e != nil {
				return e
			}
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	work := &app.PRInspection{Service: s}
	server := &Server{Service: s, PRInspection: work}
	admin, runner := server.AdminHandler(), server.RunnerHandler()
	request := func(handler http.Handler, method, route, auth, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, route, bytes.NewBufferString(body))
		r.Host = "127.0.0.1:8080"
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Authorization", "Bearer "+auth)
		r.Header.Set("Idempotency-Key", "pr-audit-request")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	get := "/api/v1/pr-inspection/pr_a/review-audit"
	post := "/api/v1/pr-inspection/pr_a/human-review-request"
	body := `{"expected_version":1,"head":"` + head + `","base":"` + base + `","reason":"review exact comparison"}`
	for _, route := range []struct{ method, path, body string }{{"GET", get, ""}, {"POST", post, body}} {
		if got := request(runner, route.method, route.path, token, route.body); got.Code != 404 {
			t.Fatalf("Runner exposes Owner audit %s %d", route.path, got.Code)
		}
		if got := request(admin, route.method, route.path, nodeToken, route.body); got.Code != 403 {
			t.Fatalf("node bypassed Owner route %s %d", route.path, got.Code)
		}
	}
	if got := request(admin, "GET", get, token, ""); got.Code != 200 || !strings.Contains(got.Body.String(), `"review_policy_met":false`) {
		t.Fatal(got.Code, got.Body.String())
	}
	if got := request(admin, "POST", post, token, body); got.Code != 200 || !strings.Contains(got.Body.String(), `"recorded_not_sent"`) {
		t.Fatal(got.Code, got.Body.String())
	}
}
