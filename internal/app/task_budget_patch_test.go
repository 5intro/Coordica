package app

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// A migrated task may have zero cumulative allowance despite having recorded
// usage. Budget-only changes never settle an execution or change its hold.
func TestTaskBudgetRepairOnlyPreservesUnchangedAllowanceAndAccounting(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		for _, budget := range []int64{0, 3600, 10} {
			t.Run(fmt.Sprintf("enforce=%v/budget=%d", enabled, budget), func(t *testing.T) {
				ctx := t.Context()
				f := newServiceFixture(t)
				setTestTimeLimits(t, f.s, enabled)
				task := f.task
				task.BudgetSeconds, task.UsedSeconds = budget, 20
				task.MaxRepairs, task.Repairs = 1, 1
				task.MaxRetries, task.Retries = 2, 1
				task.HoldReason = "human_decision"
				if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
					return tx.Put("task", task.ID, task)
				}); err != nil {
					t.Fatal(err)
				}
				before := f.snapshot(t)
				in := domain.BudgetRequest{ExpectedVersion: task.Version, MaxRepairs: new(2), Reason: "One additional repair"}
				raw, err := f.s.TaskBudget(ctx, f.owner, "budget-repair-only", task.ID, in)
				got := decodeTest[domain.Task](t, raw, err)
				want := task
				want.MaxRepairs++
				want.Version++
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("changed unrelated task fields: got %+v want %+v", got, want)
				}
				after := f.snapshot(t)
				if !reflect.DeepEqual(before.Automation, after.Automation) || !reflect.DeepEqual(before.Project, after.Project) ||
					!reflect.DeepEqual(before.Runs, after.Runs) || !reflect.DeepEqual(before.Candidates, after.Candidates) {
					t.Fatal("budget amendment changed policy, execution, candidate or cumulative statistics")
				}
				if len(after.Events) == 0 {
					t.Fatal("missing audit")
				}
				var audited bool
				for _, e := range after.Events {
					audited = audited || e.Kind == "task.budget" && e.ObjectID == task.ID &&
						strings.Contains(e.Detail, "修复上限 1 -> 2") &&
						strings.Contains(e.Detail, fmt.Sprintf("累计时限 %ds -> %ds", budget, budget)) &&
						strings.Contains(e.Detail, "重试上限 2 -> 2")
				}
				if !audited {
					t.Fatal("audit did not retain previous and new limits", after.Events)
				}
				replayed, err := f.s.TaskBudget(ctx, f.owner, "budget-repair-only", task.ID, in)
				if err != nil || string(replayed) != string(raw) || !reflect.DeepEqual(after.Tasks, f.snapshot(t).Tasks) {
					t.Fatal("duplicate click changed accounting", err)
				}
				_, err = f.s.TaskBudget(ctx, f.owner, "different-key-stale", task.ID, in)
				var problem *domain.Error
				if !errors.As(err, &problem) || problem.Code != "version_conflict" {
					t.Fatal("stale version accepted", err)
				}
				if f.claim(t, "no-work-until-restore") != nil {
					t.Fatal("budget-only amendment silently restored held task")
				}
			})
		}
	}
}

func TestTaskBudgetExplicitZeroAndLegacyCompleteRequest(t *testing.T) {
	for _, scenario := range []string{"clear-confirmed", "clear-unconfirmed", "clear-without-zero", "clear-with-positive", "preserve-zero", "legacy-positive", "legacy-below-used", "invalid-repair-count", "invalid-retry-count", "empty-fields"} {
		t.Run(scenario, func(t *testing.T) {
			f := newServiceFixture(t)
			task := f.task
			task.UsedSeconds, task.Repairs, task.Retries = 12, 1, 1
			in := domain.BudgetRequest{ExpectedVersion: task.Version, Reason: "Owner amendment"}
			want := task
			want.Version++
			ok := true
			switch scenario {
			case "clear-confirmed":
				in.BudgetSeconds, in.ClearTimeLimit = new(int64(0)), true
				want.BudgetSeconds = 0
			case "clear-unconfirmed":
				in.BudgetSeconds, ok = new(int64(0)), false
			case "clear-without-zero":
				in.MaxRepairs, in.ClearTimeLimit, ok = new(2), true, false
			case "clear-with-positive":
				in.BudgetSeconds, in.ClearTimeLimit, ok = new(int64(999)), true, false
			case "preserve-zero":
				task.BudgetSeconds, want.BudgetSeconds = 0, 0
				in.BudgetSeconds, in.MaxRepairs = new(int64(0)), new(3)
				want.MaxRepairs = 3
			case "legacy-positive":
				in.BudgetSeconds, in.MaxRepairs, in.MaxRetries = new(int64(7200)), new(3), new(4)
				want.BudgetSeconds, want.MaxRepairs, want.MaxRetries = 7200, 3, 4
			case "legacy-below-used":
				in.BudgetSeconds, in.MaxRepairs, in.MaxRetries, ok = new(int64(11)), new(3), new(4), false
			case "invalid-repair-count":
				in.MaxRepairs, ok = new(0), false
			case "invalid-retry-count":
				in.MaxRetries, ok = new(0), false
			case "empty-fields":
				ok = false
			}
			if err := f.s.DB.Update(t.Context(), func(tx *store.Tx) error { return tx.Put("task", task.ID, task) }); err != nil {
				t.Fatal(err)
			}
			before := f.snapshot(t)
			raw, err := f.s.TaskBudget(t.Context(), f.owner, "amend", task.ID, in)
			if !ok {
				if err == nil || !reflect.DeepEqual(before.Tasks, f.snapshot(t).Tasks) || !reflect.DeepEqual(before.Events, f.snapshot(t).Events) {
					t.Fatal("invalid amendment changed state", err)
				}
				return
			}
			got := decodeTest[domain.Task](t, raw, err)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("wrong explicit amendment: got %+v want %+v", got, want)
			}
		})
	}
}

func TestTaskBudgetVersionConflictAndSettlementFences(t *testing.T) {
	t.Run("concurrent versions", func(t *testing.T) {
		f := newServiceFixture(t)
		in := domain.BudgetRequest{ExpectedVersion: f.task.Version, MaxRepairs: new(3), Reason: "Approve one repair"}
		var wg sync.WaitGroup
		results := make(chan error, 2)
		for _, key := range []string{"counter-a", "counter-b"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := f.s.TaskBudget(t.Context(), f.owner, key, f.task.ID, in)
				results <- err
			}()
		}
		wg.Wait()
		close(results)
		var succeeded, conflicted int
		for err := range results {
			if err == nil {
				succeeded++
			} else {
				var problem *domain.Error
				if errors.As(err, &problem) && problem.Code == "version_conflict" {
					conflicted++
				}
			}
		}
		if succeeded != 1 || conflicted != 1 || f.snapshot(t).Tasks[0].Version != f.task.Version+1 {
			t.Fatalf("version race lost: succeeded %d conflict %d", succeeded, conflicted)
		}
	})
	for _, state := range []string{"active", "unsettled", "node-owner"} {
		t.Run(state, func(t *testing.T) {
			f := newServiceFixture(t)
			actor := f.owner
			switch state {
			case "active":
				if f.claim(t, "active-run") == nil {
					t.Fatal("missing active fixture")
				}
			case "unsettled":
				task := f.task
				task.ReservedSeconds = 1
				if err := f.s.DB.Update(t.Context(), func(tx *store.Tx) error { return tx.Put("task", task.ID, task) }); err != nil {
					t.Fatal(err)
				}
			case "node-owner":
				actor = f.node
			}
			before := f.snapshot(t)
			task := before.Tasks[0]
			_, err := f.s.TaskBudget(t.Context(), actor, "denied-amend", task.ID, domain.BudgetRequest{
				ExpectedVersion: task.Version, MaxRepairs: new(3), Reason: "unsafe change",
			})
			after := f.snapshot(t)
			if err == nil || !reflect.DeepEqual(before.Tasks, after.Tasks) || !reflect.DeepEqual(before.Runs, after.Runs) || !reflect.DeepEqual(before.Events, after.Events) {
				t.Fatal("unsafe amendment changed state", err)
			}
		})
	}
}

func TestTaskBudgetRepairOnlyRetainsFixedCandidateForDirectedResume(t *testing.T) {
	f := newITFixture(t)
	ctx := t.Context()
	start := f.snapshot(t).Tasks[0]
	raw, err := f.s.BindTaskRouting(ctx, f.owner, "budget-direction", start.ID, domain.TaskRoutingRequest{
		ExpectedVersion: start.Version, DevelopmentNodeID: f.node.NodeID, MergeNodeID: "center", Reason: "Pin original machine",
	})
	start = itDecode[domain.Task](t, raw, err)
	raw, err = f.s.TaskBudget(ctx, f.owner, "unlimited-and-zero-repairs", start.ID, domain.BudgetRequest{
		ExpectedVersion: start.Version, BudgetSeconds: new(int64(0)), ClearTimeLimit: true,
		MaxRepairs: new(0), Reason: "Fixture old no-repair policy",
	})
	start = itDecode[domain.Task](t, raw, err)
	f.implement(t, "src/budget-feature.txt")
	candidate := f.candidate(t)
	review := f.claim(t, "review")
	if _, err = f.s.Complete(ctx, f.node, "budget-review-rejected", review.Run.ID, domain.CompleteRequest{
		Generation: review.Run.Generation, Status: "succeeded", Quiescent: true, SessionID: "fixture-review",
		Review: testReview(review, domain.Review{Candidate: candidate.Commit, Verdict: "changes_requested",
			Summary: "Review finished; repair required", Findings: []string{"Correct actual source behavior"}}),
	}); err != nil {
		t.Fatal(err)
	}
	before := f.snapshot(t)
	held := before.Tasks[0]
	if held.HoldReason != "human_decision" || held.MaxRepairs != 0 || held.Repairs != 0 || held.BudgetSeconds != 0 {
		t.Fatal("missing fixture hold", held)
	}
	in := domain.BudgetRequest{ExpectedVersion: held.Version, MaxRepairs: new(1), Reason: "Approve one repair; preserve timing"}
	raw, err = f.s.TaskBudget(ctx, f.owner, "bounded-amend", held.ID, in)
	got := itDecode[domain.Task](t, raw, err)
	want := held
	want.Version++
	want.MaxRepairs++
	after := f.snapshot(t)
	if !reflect.DeepEqual(after.Tasks[0], want) || !reflect.DeepEqual(before.Runs, after.Runs) ||
		!reflect.DeepEqual(before.Candidates, after.Candidates) || !reflect.DeepEqual(before.Automation, after.Automation) {
		t.Fatal("amendment modified fixed candidate, routing, state or accounting")
	}
	sf := &serviceFixture{s: f.s, owner: f.owner, node: f.node}
	if got := sf.recoveryClaim(t, f.node, "still-held", recoveryCapabilities("codex")); got != nil {
		t.Fatal("amendment automatically restored task", got)
	}
	req := domain.VersionRequest{ExpectedVersion: got.Version}
	raw, err = f.s.TaskAction(ctx, f.owner, "explicit-resume", got.ID, "resume", req)
	resumed := itDecode[domain.Task](t, raw, err)
	replayed, err := f.s.TaskAction(ctx, f.owner, "explicit-resume", got.ID, "resume", req)
	if err != nil || string(replayed) != string(raw) || resumed.Repairs != 1 || resumed.MaxRepairs != 1 ||
		resumed.BudgetSeconds != 0 || resumed.UsedSeconds != held.UsedSeconds || resumed.Retries != held.Retries {
		t.Fatal("explicit recovery did not spend exactly one repair", resumed, err)
	}
	assigned := f.claim(t, "implement")
	if assigned.Run.Base != candidate.Commit || assigned.Run.NodeID != f.node.NodeID || assigned.Task.Repairs != 1 {
		t.Fatal("recovery lost original candidate or host", assigned)
	}
}
