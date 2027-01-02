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

func TestExternalPRReviewPreviewOwnerRouteOnly(t *testing.T) {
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
	ownerToken := strings.TrimSpace(string(raw))
	nodeToken := "synthetic-node"
	if e = db.Update(context.Background(), func(tx *store.Tx) error {
		if e := tx.Put("node", "node_1", domain.Node{ID: "node_1"}); e != nil {
			return e
		}
		return tx.Put("credential", app.Hash(nodeToken), domain.Credential{ID: "node_1", NodeID: "node_1", Role: "node", Hash: app.Hash(nodeToken)})
	}); e != nil {
		t.Fatal(e)
	}
	server := &Server{Service: s, PRInspection: &app.PRInspection{Service: s}}
	admin, runner := server.AdminHandler(), server.RunnerHandler()
	request := func(handler http.Handler, auth, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/pr-inspection/pr_fixture/independent-review-preview", bytes.NewBufferString(body))
		r.Host = "127.0.0.1:8080"
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Authorization", "Bearer "+auth)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if got := request(runner, ownerToken, "{}"); got.Code != 404 {
		t.Fatal("owner endpoint exposed on runner listener", got.Code)
	}
	if got := request(admin, nodeToken, "{}"); got.Code != 403 {
		t.Fatal("node got owner preview", got.Code)
	}
	if got := request(admin, ownerToken, "{}"); got.Code != 400 {
		t.Fatal("missing selector accepted", got.Code, got.Body.String())
	}
	if got := request(admin, ownerToken, `{"github_user_id":6}`); got.Code != 400 {
		t.Fatal("self-reported identity accepted", got.Code)
	}
}
