package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func saveContinuousFormalPlan(t *testing.T, f *serviceFixture, g domain.ContinuousPlanningAuthorization, key, title string, expected int64) domain.AcceptancePlan {
	t.Helper()
	var req domain.Requirement
	if err := f.s.DB.View(context.Background(), func(tx *store.Tx) error { return tx.Get("requirement", g.RequirementIDs[0], &req) }); err != nil {
		t.Fatal(err)
	}
	raw, err := (TestCatalog{Service: f.s}).SaveAcceptance(context.Background(), f.owner, key, domain.AcceptanceSave{ExpectedRequirementVersion: req.Version, ExpectedVersion: expected, Plan: domain.AcceptancePlan{RequirementID: req.ID, Revision: domain.RequirementRevisionNumber(req), Criteria: []domain.AcceptanceCriterion{{ID: "criterion_a", Title: title, Method: "manual"}}}})
	return decodeTest[domain.AcceptancePlan](t, raw, err)
}

func TestContinuousPlanningFormalAcceptancePinReserveAndPrompt(t *testing.T) {
	for _, mode := range []string{"absent", "unchanged", "new_after_queue", "edit_after_queue", "same_content_new_version", "legacy_unpinned", "same_version_changed_digest"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			f, g := continuousFixture(t)
			var plan domain.AcceptancePlan
			if mode != "absent" && mode != "new_after_queue" {
				plan = saveContinuousFormalPlan(t, f, g, "create-plan", "EXACT_FORMAL_CRITERION", 0)
			}
			w := &PlanningWorker{Service: f.s}
			if err := w.queueContinuousPlanning(ctx); err != nil {
				t.Fatal(err)
			}
			rs := continuousRuns(t, f)
			if len(rs) != 1 {
				t.Fatal(rs)
			}
			b := rs[0].ContinuousPlanning
			pin := b.AcceptancePlanPin
			if pin == nil || pin.Exists != (plan.Version > 0) || pin.Version != plan.Version || pin.Revision != g.RequirementRevisions[g.RequirementIDs[0]] || (pin.Digest != "") != pin.Exists {
				t.Fatal(pin)
			}
			switch mode {
			case "new_after_queue":
				saveContinuousFormalPlan(t, f, g, "new-plan", "NEW_CRITERION", 0)
			case "edit_after_queue":
				saveContinuousFormalPlan(t, f, g, "edit-plan", "EDITED_CRITERION", plan.Version)
			case "same_content_new_version":
				saveContinuousFormalPlan(t, f, g, "edit-plan", "EXACT_FORMAL_CRITERION", plan.Version)
			case "legacy_unpinned":
				if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
					r := rs[0]
					r.ContinuousPlanning.AcceptancePlanPin = nil
					return tx.Put("planning_run", r.ID, r)
				}); err != nil {
					t.Fatal(err)
				}
			case "same_version_changed_digest":
				if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
					plan.Criteria[0].Title = "ALTERED_CONTENT"
					return tx.Put("acceptance_plan", plan.RequirementID, plan)
				}); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			w.Executor = planningExecFunc(func(_ context.Context, _ string, prompt string) (PlanningOutcome, error) {
				calls++
				if mode != "absent" && mode != "unchanged" {
					t.Fatal("stale event invoked model")
				}
				if strings.Contains(prompt, "EXACT_FORMAL_CRITERION") != (mode == "unchanged") || !strings.Contains(prompt, "not permission to expand write scope") || strings.Contains(prompt, "\"continuous_acceptance_plan\":") != (mode == "unchanged") {
					t.Fatalf("incorrect acceptance context: %s", mode)
				}
				raw, _ := json.Marshal(continuousResult(g))
				return PlanningOutcome{Output: string(raw), TreeStopped: true, ElapsedSeconds: 1}, nil
			})
			if err := w.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			rs = continuousRuns(t, f)
			if len(rs) != 1 {
				t.Fatal(rs)
			}
			if mode == "absent" || mode == "unchanged" {
				if calls != 1 || rs[0].State != "succeeded" || len(rs[0].TaskIDs) != 1 {
					t.Fatal(calls, rs)
				}
			} else if calls != 0 || rs[0].State != "stale" || len(rs[0].TaskIDs) != 0 || !strings.Contains(rs[0].Detail, "验收计划") {
				t.Fatal(calls, rs)
			}
			if err := w.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			if len(continuousRuns(t, f)) != 1 {
				t.Fatal("automatic duplicate event")
			}
		})
	}
}

func TestContinuousPlanningFormalAcceptancePinRejectsResultAndStopsWatch(t *testing.T) {
	for _, mode := range []string{"settle", "watch", "apply"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			f, g := continuousFixture(t)
			plan := saveContinuousFormalPlan(t, f, g, "create-plan", "ORIGINAL_FORMAL_CRITERION", 0)
			w := &PlanningWorker{Service: f.s}
			calls := 0
			if mode == "apply" {
				if err := w.queueContinuousPlanning(ctx); err != nil {
					t.Fatal(err)
				}
				r, _, _, err := w.reserve(ctx)
				if err != nil || r.ID == "" {
					t.Fatal(r, err)
				}
				if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
					r.State = "pending_result"
					res := continuousResult(g)
					r.PendingResult = &res
					return tx.Put("planning_run", r.ID, r)
				}); err != nil {
					t.Fatal(err)
				}
				saveContinuousFormalPlan(t, f, g, "edit-plan", "LATE_CRITERION", plan.Version)
				if err = w.apply(ctx, r.ID); err != nil {
					t.Fatal(err)
				}
			} else {
				w.Executor = planningExecFunc(func(exec context.Context, _ string, _ string) (PlanningOutcome, error) {
					calls++
					saveContinuousFormalPlan(t, f, g, "edit-plan", "LATE_CRITERION", plan.Version)
					if mode == "watch" {
						select {
						case <-exec.Done():
							if !errors.Is(exec.Err(), context.Canceled) {
								t.Fatalf("watch did not cancel stale event: %v", exec.Err())
							}
						case <-time.After(3 * time.Second):
							t.Fatal("stale watch did not cancel")
						}
					}
					raw, _ := json.Marshal(continuousResult(g))
					return PlanningOutcome{Output: string(raw), TreeStopped: true, ElapsedSeconds: 1}, nil
				})
				if err := w.Tick(ctx); err != nil {
					t.Fatal(err)
				}
			}
			rs := continuousRuns(t, f)
			if len(rs) != 1 || len(rs[0].TaskIDs) != 0 || rs[0].State != "stopped" && rs[0].State != "stale" {
				t.Fatal(rs)
			}
			if mode != "apply" && calls != 1 {
				t.Fatal(calls)
			}
			if err := w.queueContinuousPlanning(ctx); err != nil {
				t.Fatal(err)
			}
			if len(continuousRuns(t, f)) != 1 {
				t.Fatal("requeued changed plan")
			}
		})
	}
}
