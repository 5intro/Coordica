package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"coordica/internal/apiclient"
	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/nodeconsole"
	"coordica/internal/store"
)

type prNodeEndpointHost struct{ summary domain.PRInspectionSummary }

func (h prNodeEndpointHost) ListInspectedPRs(context.Context, string, int64) (int64, []domain.PRInspectionSummary, error) {
	return h.summary.RepositoryID, []domain.PRInspectionSummary{h.summary}, nil
}
func (h prNodeEndpointHost) ReadInspectedPR(_ context.Context, _ string, s domain.PRInspectionSummary) (domain.PRInspectionSummary, domain.PRInspectionRound, error) {
	return s, domain.PRInspectionRound{Head: s.Head, Base: s.Base, ObservedAt: s.UpdatedAt}, nil
}

func TestPRInspectionIntegratedNodeEndpointToLocalConsole(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, e := store.Open(filepath.Join(dir, "project.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s := app.New(db, dir)
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	a := app.Actor{ID: "node_1", NodeID: "node_1", Role: "node"}
	b := app.Actor{ID: "node_2", NodeID: "node_2", Role: "node"}
	owner := app.Actor{ID: "owner", Role: "owner"}
	if e = db.Update(ctx, func(tx *store.Tx) error {
		if e := tx.Put("project", "project", domain.Project{ID: "project_1", RepositoryURL: "https://github.com/owner/repo", TargetBranch: "main"}); e != nil {
			return e
		}
		for _, n := range []app.Actor{a, b} {
			if e := tx.Put("node", n.ID, domain.Node{ID: n.ID}); e != nil {
				return e
			}
			if e := tx.Put("credential", app.Hash(n.ID), domain.Credential{ID: n.ID, NodeID: n.ID, Role: "node", Hash: app.Hash(n.ID)}); e != nil {
				return e
			}
		}
		return tx.Put("task", "task_1", domain.Task{ID: "task_1", DevelopmentNodeID: a.ID, AuthorizationVersion: 3})
	}); e != nil {
		t.Fatal(e)
	}
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	work := &app.PRInspection{Service: s, Host: prNodeEndpointHost{domain.PRInspectionSummary{RepositoryID: 42, Number: 7, Head: head, Base: base, HeadBranch: "member/ordinary", BaseBranch: "main", State: "open", UpdatedAt: now}}}
	if _, e = work.Configure(ctx, owner, "enable", domain.PRInspectionSettings{Enabled: true, IntervalSeconds: 60}); e != nil {
		t.Fatal(e)
	}
	if e = work.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	st, e := work.Status(ctx, owner)
	if e != nil || len(st.Cards) != 1 {
		t.Fatal(e, st)
	}
	c := st.Cards[0]
	if _, e = work.Bind(ctx, owner, "bind", c.ID, domain.PRInspectionBindingRequest{ExpectedVersion: c.Version, TaskID: "task_1", NodeID: a.ID, Reason: "fixture"}); e != nil {
		t.Fatal(e)
	}
	srv := &Server{Service: s, PRInspection: work}
	remote := httptest.NewServer(srv.RunnerHandler())
	defer remote.Close()
	request := func(node, method, path, key string, body any) (int, []byte) {
		var buf bytes.Buffer
		if body != nil {
			if e := json.NewEncoder(&buf).Encode(body); e != nil {
				t.Fatal(e)
			}
		}
		r, e := http.NewRequest(method, remote.URL+path, &buf)
		if e != nil {
			t.Fatal(e)
		}
		r.Header.Set("Authorization", "Bearer "+node)
		r.Header.Set("Idempotency-Key", key)
		r.Header.Set("Content-Type", "application/json")
		resp, e := http.DefaultClient.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		buf.Reset()
		_, _ = buf.ReadFrom(resp.Body)
		return resp.StatusCode, buf.Bytes()
	}
	code, raw := request(a.ID, "GET", "/api/v1/runner/pr-inspection", "", nil)
	var g domain.PRInspectionNodeGrant
	if code != 200 || json.Unmarshal(raw, &g) != nil || !g.Valid() || g.NodeID != a.ID {
		t.Fatal(code, string(raw))
	}
	code, raw = request(b.ID, "GET", "/api/v1/runner/pr-inspection", "", nil)
	if code != 200 || strings.TrimSpace(string(raw)) != "null" {
		t.Fatal("foreign grant", code, string(raw))
	}
	receipt := domain.PRInspectionNodeReceipt{Grant: g, Observation: &domain.PRInspectionNodeObservation{Reviews: []domain.PRInspectionNodeReview{{ID: 4, AuthorID: 5, State: "APPROVED", Commit: head}}}}
	if code, _ = request(b.ID, "POST", "/api/v1/runner/pr-inspection/receipt", g.ID, receipt); code != 403 {
		t.Fatal("foreign receipt", code)
	}
	if code, raw = request(a.ID, "POST", "/api/v1/runner/pr-inspection/receipt", g.ID, receipt); code != 200 {
		t.Fatal(code, string(raw))
	}
	for _, n := range []app.Actor{a, b} {
		client, e := apiclient.New(remote.URL, n.ID, "")
		if e != nil {
			t.Fatal(e)
		}
		local := (&nodeconsole.Server{API: client, ExpectedNodeID: n.ID}).Handler()
		browser := httptest.NewRequest("GET", "http://127.0.0.1:8081/api/v1/local/pr-inspection/status", nil)
		browser.RemoteAddr = "127.0.0.1:52000"
		w := httptest.NewRecorder()
		local.ServeHTTP(w, browser)
		var out domain.PRInspectionNodeStatus
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.NodeID != n.ID || out.ProjectID != "project_1" {
			t.Fatal(w.Code, w.Body.String())
		}
		if n.ID == a.ID && (len(out.Cards) != 1 || out.Cards[0].Observation == nil || out.Cards[0].ObservationHead != head) {
			t.Fatal("own observation missing", out)
		}
		if n.ID == b.ID && (len(out.Cards) != 0 || out.Cards == nil) {
			t.Fatal("foreign/empty cards", out)
		}
	}
	if code, _ = request(a.ID, "GET", "/api/v1/pr-inspection/"+c.ID+"/file?path=foo", "", nil); code != 404 {
		t.Fatal("owner preview exposed", code)
	}
}
