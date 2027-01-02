package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestTaskCreationAndOwnerBudgetLimitsAreDistinct(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	for _, field := range []string{"max_repairs", "max_retries"} {
		for _, limit := range []int{-1, 0, 2, 6, domain.MaxOwnerTaskRepairs, domain.MaxOwnerTaskRepairs + 1} {
			draft := domain.Task{Title: "New task", Description: "Only implementation", Acceptance: "Tests pass", Tool: "codex", AllowedPaths: []string{"src/**"}}
			if field == "max_repairs" {
				draft.MaxRepairs = limit
			} else {
				draft.MaxRetries = limit
			}
			raw, err := f.s.CreateTask(ctx, f.owner, fmt.Sprintf("create-%s-%d", field, limit), draft)
			if limit < 0 || limit > domain.MaxTaskRepairs {
				var problem *domain.Error
				if !errors.As(err, &problem) || problem.Code != "invalid_input" || !strings.Contains(problem.Message, field) || !strings.Contains(problem.Message, "调整预算") {
					t.Fatalf("new %s=%d did not precisely explain initial limit: %v", field, limit, err)
				}
				continue
			}
			got := decodeTest[domain.Task](t, raw, err)
			if got.State != "draft" || got.MaxRepairs != draft.MaxRepairs || got.MaxRetries != draft.MaxRetries || got.Repairs != 0 || got.Retries != 0 {
				t.Fatalf("created task changed initial counts: %+v", got)
			}
		}
	}
	// The same saved draft can explicitly receive a higher limit from Owner;
	// budget adjustment does not silently approve or schedule it.
	raw, err := f.s.CreateTask(ctx, f.owner, "owner-draft", domain.Task{
		Title: "Owner amendment", Description: "Change source", Acceptance: "Verified", Tool: "codex", AllowedPaths: []string{"src/**"}, MaxRepairs: 2, MaxRetries: 2,
	})
	draft := decodeTest[domain.Task](t, raw, err)
	raw, err = f.s.TaskBudget(ctx, f.owner, "owner-six", draft.ID, domain.BudgetRequest{
		ExpectedVersion: draft.Version, MaxRepairs: new(6), MaxRetries: new(domain.MaxOwnerTaskRetries), Reason: "Explicitly authorize additional finite repair/retry capacity",
	})
	got := decodeTest[domain.Task](t, raw, err)
	want := draft
	want.Version++
	want.MaxRepairs, want.MaxRetries = 6, domain.MaxOwnerTaskRetries
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("budget changed unrelated state: got %+v want %+v", got, want)
	}
	_, err = f.s.TaskBudget(ctx, f.owner, "over-limit", got.ID, domain.BudgetRequest{ExpectedVersion: got.Version, MaxRepairs: new(domain.MaxOwnerTaskRepairs + 1), Reason: "too much"})
	if err == nil || !strings.Contains(err.Error(), "max_repairs") {
		t.Fatalf("wrong amendment error: %v", err)
	}
	// Scope changes revalidate the saved task, but cannot enlarge its existing
	// budget nor discard consumed counts because it was explicitly amended.
	raw, err = f.s.Scope(ctx, f.owner, "scope-after-budget", got.ID, domain.ScopeRequest{ExpectedVersion: got.Version, AllowedPaths: []string{"src/a.txt"}, Reason: "Narrow scope"})
	scoped := decodeTest[domain.Task](t, raw, err)
	if scoped.MaxRepairs != 6 || scoped.MaxRetries != domain.MaxOwnerTaskRetries || scoped.Repairs != 0 || scoped.Retries != 0 || scoped.State != "draft" {
		t.Fatalf("scope changed preserved budget: %+v", scoped)
	}
	// Manual Owner approval works without forcing a second budget amendment.
	raw, err = f.s.TaskAction(ctx, f.owner, "approve-amended", scoped.ID, "approve", domain.VersionRequest{ExpectedVersion: scoped.Version})
	approved := decodeTest[domain.Task](t, raw, err)
	if approved.MaxRepairs != 6 || approved.ApprovedVersion == 0 {
		t.Fatalf("manual approval failed: %+v", approved)
	}

	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		approved.Repairs, approved.Retries = 2, 1
		return tx.Put("task", approved.ID, approved)
	}); err != nil {
		t.Fatal(err)
	}

	// Read the same persisted record from a freshly opened store, as on restart.
	reopened, err := store.Open(filepath.Join(f.s.Dir, "coordica.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var after domain.Task
	if err := reopened.View(ctx, func(tx *store.Tx) error { return tx.Get("task", approved.ID, &after) }); err != nil || !reflect.DeepEqual(after, approved) {
		t.Fatalf("restart changed budget or counters: %+v %v", after, err)
	}
	a, _ := chatFixture(t, f)
	detail, err := f.s.ChatItem(ctx, a, domain.ChatItemQuery{Kind: "tasks", ID: approved.ID})
	if err != nil || detail.Item.TaskBudget == nil {
		t.Fatalf("MCP read projection lacks budget facts: %+v %v", detail, err)
	}
	b := detail.Item.TaskBudget
	if b.MaxRepairs != 6 || b.RepairsUsed != 2 || b.RepairsRemaining != 4 || b.MaxRetries != domain.MaxOwnerTaskRetries || b.RetriesRemaining != domain.MaxOwnerTaskRetries-1 || b.InitialRepairLimit != domain.MaxTaskRepairs || b.OwnerRepairLimit != domain.MaxOwnerTaskRepairs {
		t.Fatalf("MCP budget counts/policy drift: %+v", b)
	}
	if _, err := f.s.TaskBudget(ctx, a, "chat-must-not-amend", approved.ID, domain.BudgetRequest{ExpectedVersion: approved.Version, MaxRepairs: new(7), Reason: "no authority"}); err == nil {
		t.Fatal("MCP read projection acquired Owner mutation authority")
	}
}

func TestTaskBudgetLimitsTrialSingleRunRemainsZero(t *testing.T) {
	f := newServiceFixture(t)
	task := f.task
	task.CodexPilotNodeID, task.MaxRepairs, task.MaxRetries = "trial-host", 0, 0
	if err := f.s.DB.Update(t.Context(), func(tx *store.Tx) error { return tx.Put("task", task.ID, task) }); err != nil {
		t.Fatal(err)
	}
	facts := domain.TaskBudgetFacts(task)
	if !facts.TrialSingleRun || facts.InitialRepairLimit != 0 || facts.InitialRetryLimit != 0 || facts.OwnerRepairLimit != 0 || facts.OwnerRetryLimit != 0 {
		t.Fatal(facts)
	}
	if _, err := f.s.TaskBudget(t.Context(), f.owner, "trial-amend", task.ID, domain.BudgetRequest{ExpectedVersion: task.Version, MaxRepairs: new(6), Reason: "not permitted"}); err == nil || !strings.Contains(err.Error(), "max_repairs") {
		t.Fatalf("trial budget expanded: %v", err)
	}
}
