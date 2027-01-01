package app

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// A brief is advisory evidence only. Its action identifiers must exactly match
// the recorded choices; related tasks must exist. Old receipts remain valid.
func (s *Service) majorDecision(tx *store.Tx, r domain.PlanningRun, d domain.PlanningDocument, q domain.MajorDecisionProposal) error {
	if b := q.Brief; b != nil {
		if !domain.ChatText(b.Question, 2048, true) || !domain.ChatText(b.Why, 8192, true) ||
			!domain.ChatText(b.Rationale, 8192, true) || len(b.Options) < 1 || len(b.Options) > 12 ||
			len(b.Options) != len(q.Actions) || !slices.Contains(q.Actions, b.Recommendation) || len(b.RelatedTaskIDs) > 128 {
			return domain.Fail("invalid_input", "invalid decision brief")
		}
		seen := map[string]bool{}
		for _, o := range b.Options {
			if !slices.Contains(q.Actions, o.Action) || seen[o.Action] || !domain.ChatText(o.Label, 512, true) || !domain.ChatText(o.Impact, 8192, true) {
				return domain.Fail("invalid_input", "invalid decision option")
			}
			seen[o.Action] = true
		}
		for _, id := range b.RelatedTaskIDs {
			var t domain.Task
			if !domain.ChatIdentifier.MatchString(id) || tx.Get("task", id, &t) != nil {
				return domain.Fail("invalid_input", "decision task not found")
			}
		}
		slices.Sort(b.RelatedTaskIDs)
		b.RelatedTaskIDs = slices.Compact(b.RelatedTaskIDs)
		// Within the same exact Leader result, coalesce identical briefs with
		// different related tasks. Keep all original source/version fencing.
		all, err := store.List[domain.Decision](tx, "decision")
		if err != nil {
			return err
		}
		for _, old := range all {
			if old.Status != "open" || old.SourceKind != "planning_run" || old.SourceID != r.ID || old.SourceVersion != r.Version ||
				old.DocumentVersion != d.Version || old.AuthorizationVersion != d.AuthorizationVersion ||
				old.Kind != q.Kind || old.Evidence != q.Evidence || !reflect.DeepEqual(old.Actions, q.Actions) || old.Brief == nil {
				continue
			}
			x, y := *old.Brief, *b
			x.RelatedTaskIDs, y.RelatedTaskIDs = nil, nil
			if !reflect.DeepEqual(x, y) {
				continue
			}
			ids := append(append([]string{}, old.Brief.RelatedTaskIDs...), b.RelatedTaskIDs...)
			slices.Sort(ids)
			ids = slices.Compact(ids)
			if slices.Equal(ids, old.Brief.RelatedTaskIDs) {
				return nil
			}
			old.Brief.RelatedTaskIDs = ids
			old.Version++
			if err = tx.Put("decision", old.ID, old); err != nil {
				return err
			}
			return s.audit(tx, Actor{ID: "center"}, "decision.related_tasks", old.ID, "same exact Leader question")
		}
	}
	return s.storeDecision(tx, "planning_run", r.ID, r.Version, d, q.Kind, q.Evidence, q.Actions, q.Brief)
}

// Same-question grouping is deliberately conservative. The source-specific
// grant and decision versions are all checked in one transaction.
func sameDecisionQuestion(a, b domain.Decision) bool {
	if a.Brief == nil || b.Brief == nil || a.SourceKind != "planning_run" || b.SourceKind != "planning_run" ||
		a.DocumentVersion != b.DocumentVersion || a.AuthorizationVersion != b.AuthorizationVersion ||
		a.Kind != b.Kind || a.Evidence != b.Evidence || !reflect.DeepEqual(a.Actions, b.Actions) {
		return false
	}
	switch a.Kind {
	case "unknown_live", "scope_wait_stop", "planning_expired", "planning_failure", "invalid_result", "invalid_plan":
		return false
	}
	x, y := *a.Brief, *b.Brief
	x.RelatedTaskIDs, y.RelatedTaskIDs = nil, nil
	return reflect.DeepEqual(x, y)
}

func (s *Service) ResolveDecisionGroup(ctx context.Context, a Actor, key string, req domain.DecisionGroupResolveRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if len(req.Members) < 2 || len(req.Members) > 128 || !domain.ChatText(req.Evidence, 8192, true) ||
		req.Action == "confirm_stopped" || req.Action == "confirm_run_stopped" || req.Action == "inspect_run" {
		return nil, domain.Fail("invalid_input", "group requires exact advisory decision members and evidence")
	}
	return s.mutate(ctx, a, key, "decision.group.resolve", req, func(tx *store.Tx) (any, error) {
		var goal domain.PlanningDocument
		if err := tx.Get("planning_document", "current", &goal); err != nil {
			return nil, err
		}
		members := make([]domain.Decision, 0, len(req.Members))
		ids := map[string]bool{}
		for _, m := range req.Members {
			if ids[m.ID] {
				return nil, domain.Fail("invalid_input", "duplicate decision member")
			}
			ids[m.ID] = true
			var v domain.Decision
			if err := tx.Get("decision", m.ID, &v); err != nil {
				return nil, err
			}
			if v.Version != m.ExpectedVersion || v.SourceVersion != m.ExpectedSourceVersion || v.DocumentVersion != goal.Version ||
				v.AuthorizationVersion != goal.AuthorizationVersion || v.Status != "open" || !slices.Contains(v.Actions, req.Action) ||
				!sameDecisionQuestion(v, v) || len(members) > 0 && !sameDecisionQuestion(members[0], v) {
				return nil, domain.Fail("version_conflict", "decision group or source changed")
			}
			var r domain.PlanningRun
			if err := tx.Get("planning_run", v.SourceID, &r); err != nil {
				return nil, err
			}
			if r.Version != v.SourceVersion {
				return nil, domain.Fail("version_conflict", "planning source changed")
			}
			members = append(members, v)
		}
		all, err := store.List[domain.Decision](tx, "decision")
		if err != nil {
			return nil, err
		}
		for _, v := range all {
			if v.Status == "open" && sameDecisionQuestion(members[0], v) && !ids[v.ID] {
				return nil, domain.Fail("version_conflict", "decision group membership changed")
			}
		}
		for i := range members {
			v := &members[i]
			v.Status = "resolved"
			v.Resolution = req.Action + ": " + req.Evidence
			v.Version++
			if err = tx.Put("decision", v.ID, *v); err != nil {
				return nil, err
			}
			if err = s.audit(tx, a, "decision.resolved", v.ID, v.Resolution); err != nil {
				return nil, err
			}
		}
		return members, nil
	})
}
