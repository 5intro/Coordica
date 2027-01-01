package app

import (
	"context"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestDecisionGroupAtomicFencesAndHistory(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	d := domain.PlanningDocument{Version: 1, AuthorizationVersion: 1}
	brief := &domain.DecisionBrief{Question: "Which design?", Why: "Changes approved interface", Recommendation: "edit_goal", Rationale: "Lower migration cost",
		Options: []domain.DecisionOption{{Action: "edit_goal", Label: "Revise interface", Impact: "Separate authorization"}, {Action: "dismiss", Label: "Keep current", Impact: "No changes"}}, RelatedTaskIDs: []string{f.task.ID}}
	q := domain.MajorDecisionProposal{Kind: "architecture", Evidence: "same evidence", Actions: []string{"edit_goal", "dismiss"}, Brief: brief}
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		if err := tx.Put("planning_document", "current", d); err != nil {
			return err
		}
		for _, id := range []string{"plan-a", "plan-b", "plan-c"} {
			r := domain.PlanningRun{ID: id, Version: 2, TreeStopped: true, State: "succeeded"}
			if err := tx.Put("planning_run", id, r); err != nil {
				return err
			}
			if err := f.s.majorDecision(tx, r, d, q); err != nil {
				return err
			}
			if err := f.s.majorDecision(tx, r, d, q); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	read := func() []domain.Decision {
		var all []domain.Decision
		if err := f.s.DB.View(ctx, func(tx *store.Tx) error {
			var err error
			all, err = store.List[domain.Decision](tx, "decision")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return all
	}
	all := read()
	if len(all) != 3 {
		t.Fatalf("expected deduped source records, got %d", len(all))
	}
	req := domain.DecisionGroupResolveRequest{Action: "edit_goal", Evidence: "Owner agreed"}
	for _, v := range all {
		req.Members = append(req.Members, domain.DecisionGroupMember{ID: v.ID, ExpectedVersion: v.Version, ExpectedSourceVersion: v.SourceVersion})
	}
	partial := req
	partial.Members = append([]domain.DecisionGroupMember{}, req.Members[:2]...)
	if _, err := f.s.ResolveDecisionGroup(ctx, f.owner, "partial", partial); err == nil {
		t.Fatal("omitted identical decision accepted")
	}
	req.Members[1].ExpectedSourceVersion++
	if _, err := f.s.ResolveDecisionGroup(ctx, f.owner, "stale", req); err == nil {
		t.Fatal("stale member accepted")
	}
	for _, v := range read() {
		if v.Status != "open" {
			t.Fatal("partial resolution")
		}
	}
	req.Members[1].ExpectedSourceVersion--
	if _, err := f.s.ResolveDecisionGroup(ctx, f.node, "node", req); err == nil {
		t.Fatal("node allowed")
	}
	r, err := f.s.ResolveDecisionGroup(ctx, f.owner, "ok", req)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := f.s.ResolveDecisionGroup(ctx, f.owner, "ok", req)
	if err != nil || string(replay) != string(r) {
		t.Fatal("idempotency changed", err)
	}
	for _, v := range read() {
		if v.Status != "resolved" || v.Version != 2 || v.Resolution != "edit_goal: Owner agreed" {
			t.Fatal("receipt not retained", v)
		}
	}
	if err := f.s.DB.View(ctx, func(tx *store.Tx) error {
		var got domain.PlanningDocument
		if err := tx.Get("planning_document", "current", &got); err != nil {
			return err
		}
		if got.Version != d.Version || got.AuthorizationVersion != d.AuthorizationVersion {
			t.Fatal("group changed authority")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
