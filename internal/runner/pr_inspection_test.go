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

type viewerPatrolFixture struct {
	patrolFixture
	viewerCalls int
}

func (h *viewerPatrolFixture) AuthenticatedViewerID(context.Context) (int64, error) {
	h.viewerCalls++
	return 11, nil
}

func TestPRViewerReceiptNegotiationAndExactReplay(t *testing.T) {
	ctx := context.Background()
	g := domain.PRInspectionNodeGrant{ProjectID: "project_1", ConfigVersion: 1, CardID: "card_1", CardVersion: 1, NodeID: "node_test", Repository: "owner/repo", RepositoryID: 42, Number: 7, Head: strings.Repeat("a", 40), Base: strings.Repeat("b", 40), Attempt: 1}
	g.ID = g.Key()
	supported := false
	fail := false
	posts := 0
	var before string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/runner/pr-inspection":
			if supported {
				w.Header().Set(domain.PRInspectionViewerHeader, "1")
			}
			respond(w, g)
		case "/api/v1/runner/pr-inspection/receipt":
			posts++
			var in domain.PRInspectionNodeReceipt
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !in.Valid() {
				t.Error("invalid receipt", err)
			}
			if !supported && in.Observation.ViewerAccountID != 0 || supported && in.Observation.ViewerAccountID != 11 {
				t.Error("viewer sent to incompatible Center or absent", in.Observation)
			}
			raw, _ := json.Marshal(in)
			if fail {
				before = string(raw)
				http.Error(w, "lost ack", 503)
				return
			}
			if before != "" && before != string(raw) {
				t.Error("outbox replay changed")
			}
			respond(w, domain.PRInspectionNodeAck{ID: g.ID, Recorded: true})
		default:
			t.Error("unexpected request")
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	r := testRunner(t, srv)
	r.prPatrolSupported.Store(true)
	host := &viewerPatrolFixture{}
	if err := r.prPatrolTick(ctx, g.Repository, host); err != nil || host.viewerCalls != 0 || posts != 1 {
		t.Fatal("legacy", err, host.viewerCalls, posts)
	}
	supported = true
	fail = true
	if err := r.prPatrolTick(ctx, g.Repository, host); err == nil || host.viewerCalls != 1 || posts != 2 {
		t.Fatal("negotiated lost ack", err, host.viewerCalls, posts)
	}
	supported = false
	r.prViewerSupported.Store(false)
	if err := r.prPatrolTick(ctx, g.Repository, host); err != nil || posts != 2 {
		t.Fatal("older Center received new durable receipt", err, posts)
	}
	supported = true
	fail = false
	r.prViewerSupported.Store(true)
	if err := r.prPatrolTick(ctx, g.Repository, host); err != nil || posts != 3 || host.viewerCalls != 1 {
		t.Fatal("replay failed", err, posts, host.viewerCalls)
	}
}
