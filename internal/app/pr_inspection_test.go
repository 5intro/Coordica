package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type inspectionFixtureHost struct {
	summary domain.PRInspectionSummary
	round   domain.PRInspectionRound
	err     error
	readErr error
	calls   int
}

func (h *inspectionFixtureHost) ListInspectedPRs(_ context.Context, _ string, expected int64) (int64, []domain.PRInspectionSummary, error) {
	h.calls++
	if h.err != nil {
		return 0, nil, h.err
	}
	if expected != 0 && expected != h.summary.RepositoryID {
		return 0, nil, errors.New("identity")
	}
	return h.summary.RepositoryID, []domain.PRInspectionSummary{h.summary}, nil
}
func (h *inspectionFixtureHost) ReadInspectedPR(_ context.Context, _ string, s domain.PRInspectionSummary) (domain.PRInspectionSummary, domain.PRInspectionRound, error) {
	return s, h.round, h.readErr
}

func TestPRInspectionPersistentCardAndReadOnlyFailure(t *testing.T) {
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
	actor := Actor{ID: "owner", Role: "owner"}
	node := Actor{ID: "node_a", NodeID: "node_a", Role: "node"}
	p := domain.Project{ID: "project-fixture", RepositoryURL: "https://github.com/owner/repo", TargetBranch: "main"}
	if e = db.Update(ctx, func(tx *store.Tx) error {
		if e := tx.Put("project", "project", p); e != nil {
			return e
		}
		if e := tx.Put("node", node.ID, domain.Node{ID: node.ID}); e != nil {
			return e
		}
		if e := tx.Put("node", "node_b", domain.Node{ID: "node_b"}); e != nil {
			return e
		}
		return tx.Put("task", "task_1", domain.Task{ID: "task_1", DevelopmentNodeID: node.ID})
	}); e != nil {
		t.Fatal(e)
	}
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	host := &inspectionFixtureHost{summary: domain.PRInspectionSummary{RepositoryID: 42, Number: 9, Head: head, Base: base, HeadBranch: "member/ordinary", BaseBranch: "main", Draft: true, State: "open", UpdatedAt: now}, round: domain.PRInspectionRound{Head: head, Base: base, ObservedAt: now, Reviews: []domain.PRInspectionReview{{ID: 123, State: "APPROVED", Commit: head}}, Comments: []domain.PRInspectionComment{{ID: 33, ThreadID: 33, UpdatedAt: now}}}}
	w := &PRInspection{Service: s, Host: host}
	if _, e = w.Configure(ctx, node, "denied", domain.PRInspectionSettings{Enabled: true, IntervalSeconds: 60}); e == nil {
		t.Fatal("node owner permission escalated")
	}
	if _, e = w.Configure(ctx, actor, "enable", domain.PRInspectionSettings{Enabled: true, IntervalSeconds: 60}); e != nil {
		t.Fatal(e)
	}
	if e = w.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	status, e := w.Status(ctx, actor)
	if e != nil || len(status.Cards) != 1 || status.Cards[0].Binding != nil || status.Cards[0].EvidenceCounts.Reviews != 1 || status.Cards[0].LatestRound.Reviews != nil {
		t.Fatal(e, status)
	}
	card := status.Cards[0]
	if _, e = w.Status(ctx, node); e == nil {
		t.Fatal("node exposed project PRs")
	}
	if _, e = w.Bind(ctx, actor, "bad", card.ID, domain.PRInspectionBindingRequest{ExpectedVersion: card.Version, TaskID: "task_1", NodeID: "node_b", Reason: "wrong"}); e == nil {
		t.Fatal("wrong owner attribution accepted")
	}
	if _, e = w.Bind(ctx, actor, "good", card.ID, domain.PRInspectionBindingRequest{ExpectedVersion: card.Version, TaskID: "task_1", NodeID: node.ID, Reason: "explicit read-only attribution"}); e != nil {
		t.Fatal(e)
	}
	if _, e = w.Bind(ctx, actor, "good", card.ID, domain.PRInspectionBindingRequest{ExpectedVersion: card.Version, TaskID: "task_1", NodeID: node.ID, Reason: "explicit read-only attribution"}); e != nil {
		t.Fatal("idempotent bind", e)
	}
	now = now.Add(time.Minute)
	host.round.ObservedAt = now
	if e = w.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	history, e := w.History(ctx, actor, card.ID)
	if e != nil || len(history.Rounds) != 1 || len(history.Bindings) != 1 {
		t.Fatal("duplicate scan/binding history", e, history)
	}
	// Reopen, new head and failed evidence: retain old round but never
	// label that round as evidence of the new head.
	now = now.Add(time.Minute)
	host.summary.Head = strings.Repeat("c", 40)
	host.summary.Draft = false
	host.summary.UpdatedAt = now
	host.readErr = errors.New("network")
	if e = w.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	status, e = w.Status(ctx, actor)
	if e != nil || len(status.Cards) != 1 || status.Cards[0].LatestRound.Head == status.Cards[0].Summary.Head || status.Cards[0].EvidenceFailure == "" || status.Config.FailureCode == "" {
		t.Fatal("stale evidence misreported", e, status)
	}
	// Preserve across actual SQLite reopen.
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	db, e = store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s.DB = db
	history, e = w.History(ctx, actor, card.ID)
	if e != nil || len(history.Rounds) != 1 || history.Card.Binding.NodeID != node.ID {
		t.Fatal(e, history)
	}
	// Failure backoff does not repeat or mint tasks.
	calls := host.calls
	now = now.Add(time.Second)
	if e = w.Tick(ctx); e != nil || host.calls != calls {
		t.Fatal("backoff failed", e)
	}
	host.readErr = nil
	host.round.Head = host.summary.Head
	host.round.ObservedAt = now
	host.round.Reviews = []domain.PRInspectionReview{}
	now = now.Add(3 * time.Minute)
	if e = w.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	history, e = w.History(ctx, actor, card.ID)
	if e != nil || len(history.Rounds) != 2 || history.Card.LatestRound.Head != host.summary.Head || history.Card.EvidenceFailure != "" {
		t.Fatal(e, history)
	}
	if e = db.View(ctx, func(tx *store.Tx) error {
		tasks, e := store.List[domain.Task](tx, "task")
		if e != nil {
			return e
		}
		runs, e := store.List[domain.Run](tx, "run")
		if e != nil {
			return e
		}
		if len(tasks) != 1 || len(runs) != 0 {
			t.Fatal("observation created work")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	// Project pause suppresses further remote reads.
	p.Paused = true
	if e = db.Update(ctx, func(tx *store.Tx) error { return tx.Put("project", "project", p) }); e != nil {
		t.Fatal(e)
	}
	calls = host.calls
	now = now.Add(time.Hour)
	if e = w.Tick(ctx); e != nil || host.calls != calls {
		t.Fatal("paused inspection contacted remote", e)
	}
}
