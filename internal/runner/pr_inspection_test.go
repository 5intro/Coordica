package runner

import (
	"context"
	"coordica/internal/domain"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

type patrolFixture struct{ calls int }

func (h *patrolFixture) ReadFixedInspectedPR(_ context.Context, _ string, s domain.PRInspectionSummary) (domain.PRInspectionSummary, domain.PRInspectionRound, error) {
	h.calls++
	return s, domain.PRInspectionRound{Head: s.Head, Base: s.Base, Reviews: []domain.PRInspectionReview{{ID: 1, AuthorID: 2, State: "APPROVED", Commit: s.Head}}}, nil
}
func TestPRInspectionRunnerOutboxLostAckAndLegacy(t *testing.T) {
	ctx := context.Background()
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	g := domain.PRInspectionNodeGrant{ProjectID: "project_1", ConfigVersion: 1, CardID: "card_1", CardVersion: 1, NodeID: "node_test", Repository: "owner/repo", RepositoryID: 42, Number: 7, Head: head, Base: base, Attempt: 1}
	g.ID = g.Key()
	grants, posts := 0, 0
	var first domain.PRInspectionNodeReceipt
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/runner/pr-inspection":
			grants++
			respond(w, g)
		case "/api/v1/runner/pr-inspection/receipt":
			posts++
			var receipt domain.PRInspectionNodeReceipt
			if e := json.NewDecoder(r.Body).Decode(&receipt); e != nil || !receipt.Valid() || r.Header.Get("Idempotency-Key") != g.ID {
				t.Error("bad receipt", e)
			}
			if posts == 1 {
				first = receipt
				http.Error(w, "lost ack", 503)
				return
			}
			a, _ := json.Marshal(first)
			b, _ := json.Marshal(receipt)
			if string(a) != string(b) {
				t.Error("receipt changed")
			}
			respond(w, domain.PRInspectionNodeAck{ID: g.ID, Recorded: true})
		default:
			t.Error("unexpected request", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	r := testRunner(t, server)
	host := &patrolFixture{}
	if e := r.prPatrolTick(ctx, g.Repository, host); e != nil || grants != 0 || posts != 0 {
		t.Fatal("old Center received auxiliary request", e)
	}
	r.prPatrolSupported.Store(true)
	if e := r.prPatrolTick(ctx, g.Repository, host); e == nil || grants != 1 || posts != 1 || host.calls != 1 {
		t.Fatal("lost ack", e, grants, posts, host.calls)
	}
	if _, e := os.Stat(r.prPatrolOutbox()); e != nil {
		t.Fatal(e)
	}
	r2, e := New(r.config)
	if e != nil {
		t.Fatal(e)
	}
	r2.prPatrolSupported.Store(true)
	if e = r2.prPatrolTick(ctx, g.Repository, host); e != nil || grants != 1 || posts != 2 || host.calls != 1 {
		t.Fatal("replay", e, grants, posts, host.calls)
	}
	if _, e = os.Stat(r2.prPatrolOutbox()); !os.IsNotExist(e) {
		t.Fatal("ack not cleaned", e)
	}
}
