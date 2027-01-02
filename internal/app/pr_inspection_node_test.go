package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPRInspectionNodePatrolScopeReplayAndHistory(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "pr.db")
	db, e := store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	s := New(db, dir)
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	owner := Actor{ID: "owner", Role: "owner"}
	a := Actor{ID: "node_a", NodeID: "node_a", Role: "node"}
	b := Actor{ID: "node_b", NodeID: "node_b", Role: "node"}
	p := domain.Project{ID: "project-fixture", RepositoryURL: "https://github.com/owner/repo", TargetBranch: "main"}
	if e = db.Update(ctx, func(tx *store.Tx) error {
		if e := tx.Put("project", "project", p); e != nil {
			return e
		}
		if e := tx.Put("node", a.ID, domain.Node{ID: a.ID}); e != nil {
			return e
		}
		if e := tx.Put("node", b.ID, domain.Node{ID: b.ID}); e != nil {
			return e
		}
		return tx.Put("task", "task_1", domain.Task{ID: "task_1", DevelopmentNodeID: a.ID, AuthorizationVersion: 3})
	}); e != nil {
		t.Fatal(e)
	}
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	host := &inspectionFixtureHost{summary: domain.PRInspectionSummary{RepositoryID: 42, Number: 9, Head: head, Base: base, HeadBranch: "member/ordinary", BaseBranch: "main", State: "open", AuthorID: 11, UpdatedAt: now}, round: domain.PRInspectionRound{Head: head, Base: base, ObservedAt: now}}
	w := &PRInspection{Service: s, Host: host}
	if _, e = w.Configure(ctx, owner, "enable", domain.PRInspectionSettings{Enabled: true, IntervalSeconds: 60}); e != nil {
		t.Fatal(e)
	}
	if e = w.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	status, e := w.Status(ctx, owner)
	if e != nil || len(status.Cards) != 1 {
		t.Fatal(e, status)
	}
	card := status.Cards[0]
	if _, e = w.Bind(ctx, owner, "bind", card.ID, domain.PRInspectionBindingRequest{ExpectedVersion: card.Version, TaskID: "task_1", NodeID: a.ID, Reason: "explicit attribution"}); e != nil {
		t.Fatal(e)
	}
	if g, e := w.NextNodePatrol(ctx, b); e != nil || g != nil {
		t.Fatal("foreign grant", e, g)
	}
	if st, e := w.NodePatrolStatus(ctx, b); e != nil || len(st.Cards) != 0 {
		t.Fatal("foreign card", e, st)
	}
	g, e := w.NextNodePatrol(ctx, a)
	if e != nil || g == nil || !g.Valid() || g.TaskAuthorizationVersion != 3 {
		t.Fatal(e, g)
	}
	receipt := domain.PRInspectionNodeReceipt{Grant: *g, Observation: &domain.PRInspectionNodeObservation{ViewerAccountID: 11, Reviews: []domain.PRInspectionNodeReview{{ID: 4, AuthorID: 5, State: "APPROVED", Commit: head}}}}
	if _, e = w.ReceiveNodePatrol(ctx, b, g.ID, receipt); e == nil {
		t.Fatal("foreign submission")
	}
	p.Paused = true
	if e = db.Update(ctx, func(tx *store.Tx) error { return tx.Put("project", "project", p) }); e != nil {
		t.Fatal(e)
	}
	if w.NodePatrolAdvertised(ctx, a) {
		t.Fatal("paused advertisement")
	}
	if _, e = w.ReceiveNodePatrol(ctx, a, g.ID, receipt); e == nil {
		t.Fatal("paused receipt")
	}
	p.Paused = false
	if e = db.Update(ctx, func(tx *store.Tx) error { return tx.Put("project", "project", p) }); e != nil {
		t.Fatal(e)
	}
	if _, e = w.ReceiveNodePatrol(ctx, a, g.ID, receipt); e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	db, e = store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s.DB = db
	if _, e = w.ReceiveNodePatrol(ctx, a, g.ID, receipt); e != nil {
		t.Fatal("lost ack replay", e)
	}
	h, e := w.NodePatrolHistory(ctx, owner, card.ID, 0)
	if e != nil || len(h.Records) != 1 || h.Records[0].Source != "runner_advisory" || h.Records[0].ViewerAuthorRelation != "same_account" || h.Records[0].Receipt.Observation.ViewerAccountID != 11 || !h.Records[0].ViewerCurrent {
		t.Fatal("history", e, h)
	}
	st, e := w.NodePatrolStatus(ctx, a)
	if e != nil || len(st.Cards) != 1 || st.Cards[0].Observation == nil || st.Cards[0].ObservationHead != head || st.Cards[0].Observation.ViewerAccountID != 11 || !st.Cards[0].ViewerCurrent {
		t.Fatal("status", e, st)
	}
	original, e := w.Status(ctx, owner)
	if e != nil || original.Cards[0].EvidenceCounts.Reviews != 0 {
		t.Fatal("advisory modified authority", e, original)
	}
	if g, e := w.NextNodePatrol(ctx, a); e != nil || g != nil {
		t.Fatal("no backoff", e, g)
	}
	now = now.Add(time.Minute)
	expired, e := w.NodePatrolStatus(ctx, a)
	if e != nil || len(expired.Cards) != 1 || expired.Cards[0].Observation == nil || expired.Cards[0].Observation.ViewerAccountID != 0 || expired.Cards[0].ViewerCurrent {
		t.Fatal("expired viewer shown as current", e, expired)
	}
	historic, e := w.NodePatrolHistory(ctx, owner, card.ID, 0)
	if e != nil || len(historic.Records) != 1 || historic.Records[0].ViewerCurrent || historic.Records[0].Receipt.Observation.ViewerAccountID != 11 {
		t.Fatal("history vanished or stale viewer treated current", e, historic)
	}
	g, e = w.NextNodePatrol(ctx, a)
	if e != nil || g == nil {
		t.Fatal(e, g)
	}
	if e = db.Update(ctx, func(tx *store.Tx) error {
		return tx.Put("task", "task_1", domain.Task{ID: "task_1", DevelopmentNodeID: a.ID, AuthorizationVersion: 4})
	}); e != nil {
		t.Fatal(e)
	}
	receipt.Grant = *g
	if _, e = w.ReceiveNodePatrol(ctx, a, g.ID, receipt); e == nil {
		t.Fatal("stale authorization accepted")
	}
}
