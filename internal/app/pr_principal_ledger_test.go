package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPRPrincipalLedgerOwnerVersionAndScope(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "pr.db")
	db, e := store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s := New(db, dir)
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	owner := Actor{ID: "owner", Role: "owner"}
	a := Actor{ID: "node_a", NodeID: "node_a", Role: "node"}
	b := Actor{ID: "node_b", NodeID: "node_b", Role: "node"}
	p := domain.Project{ID: "project-fixture", RepositoryURL: "https://github.com/owner/repo", TargetBranch: "main", PolicyVersion: 1}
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
	statusLedger, e := w.PrincipalLedgerStatus(ctx, owner, a.ID, card.ID)
	if e != nil || statusLedger.CurrentObservation == nil || statusLedger.State != "unconfirmed" || statusLedger.IndependentExecutionVerified {
		t.Fatal(e, statusLedger)
	}
	in := PRPrincipalLedgerRequest{Action: "confirm", ExpectedVersion: 0, ExpectedProjectID: p.ID, ExpectedRepositoryID: 42, ExpectedPolicyVersion: p.PolicyVersion, ExpectedConfigVersion: g.ConfigVersion, CardID: card.ID, ExpectedReceiptID: g.ID, ExpectedAccountID: 11, LifetimeSeconds: 120, Reason: "Owner confirms account observation"}
	if _, err := w.ChangePrincipalLedger(ctx, b, "foreign", a.ID, in); err == nil {
		t.Fatal("node changed owner association")
	}
	wrong := in
	wrong.ExpectedAccountID = 12
	if _, err := w.ChangePrincipalLedger(ctx, owner, "wrong", a.ID, wrong); err == nil {
		t.Fatal("wrong account accepted")
	}
	wrong = in
	wrong.ExpectedProjectID = "foreign-project"
	if _, err := w.ChangePrincipalLedger(ctx, owner, "wrong-project", a.ID, wrong); err == nil {
		t.Fatal("foreign project accepted")
	}
	wrong = in
	wrong.ExpectedReceiptID = "old-receipt"
	if _, err := w.ChangePrincipalLedger(ctx, owner, "wrong-receipt", a.ID, wrong); err == nil {
		t.Fatal("stale receipt accepted")
	}
	raw, e := w.ChangePrincipalLedger(ctx, owner, "confirm-principal", a.ID, in)
	if e != nil {
		t.Fatal(e)
	}
	var confirmed PRPrincipalLedgerRecord
	if e = json.Unmarshal(raw, &confirmed); e != nil || confirmed.Binding.Version != 1 {
		t.Fatal(e, confirmed)
	}
	replay, e := w.ChangePrincipalLedger(ctx, owner, "confirm-principal", a.ID, in)
	if e != nil || string(replay) != string(raw) {
		t.Fatal("idempotency", e)
	}
	if _, err := w.ChangePrincipalLedger(ctx, owner, "confirm-duplicate", a.ID, in); err == nil {
		t.Fatal("stale version duplicate")
	}
	statusLedger, e = w.PrincipalLedgerStatus(ctx, owner, a.ID, card.ID)
	if e != nil || statusLedger.State != "owner_binding_matches_observation" || !statusLedger.SharedObservedAccount || statusLedger.IndependentExecutionVerified {
		t.Fatal(e, statusLedger)
	}
	if _, err := w.PrincipalLedgerStatus(ctx, b, a.ID, card.ID); err == nil {
		t.Fatal("foreign status")
	}
	if e = db.Update(ctx, func(tx *store.Tx) error { return tx.Put("node", a.ID, domain.Node{ID: a.ID, Revoked: true}) }); e != nil {
		t.Fatal(e)
	}
	statusLedger, e = w.PrincipalLedgerStatus(ctx, owner, a.ID, card.ID)
	if e != nil || statusLedger.CurrentObservation != nil || statusLedger.Existing == nil {
		t.Fatal("revoked node still current", e, statusLedger)
	}
	in.ExpectedVersion = 1
	if _, err := w.ChangePrincipalLedger(ctx, owner, "revoked-confirm", a.ID, in); err == nil {
		t.Fatal("revoked node confirmation")
	}
	revoke := PRPrincipalLedgerRequest{Action: "revoke", ExpectedVersion: 1, ExpectedProjectID: p.ID, ExpectedRepositoryID: 42, ExpectedPolicyVersion: p.PolicyVersion, ExpectedConfigVersion: g.ConfigVersion, Reason: "Owner revoked record"}
	raw, e = w.ChangePrincipalLedger(ctx, owner, "revoke-principal", a.ID, revoke)
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(raw, &confirmed); e != nil || confirmed.Binding.Version != 2 || !confirmed.Binding.Revoked {
		t.Fatal(e, confirmed)
	}
	if e = db.View(ctx, func(tx *store.Tx) error {
		hist, err := store.List[PRPrincipalLedgerRecord](tx, prPrincipalHistoryKind)
		if err != nil {
			return err
		}
		if len(hist) != 2 {
			t.Fatalf("history count %d", len(hist))
		}
		tasks, err := store.List[domain.Task](tx, "task")
		if err != nil {
			return err
		}
		if len(tasks) != 1 || tasks[0].AuthorizationVersion != 3 {
			t.Fatal("task authority changed")
		}
		runs, err := store.List[domain.Run](tx, "run")
		if err != nil {
			return err
		}
		if len(runs) != 0 {
			t.Fatal("association created a Run")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
