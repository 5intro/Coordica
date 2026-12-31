package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func manualApprovalDraft(t *testing.T, f *serviceFixture, requirements []string, title string, budget int64) domain.Task {
	t.Helper()
	raw, err := f.s.CreateTask(context.Background(), f.owner, ID("manual-draft_"), domain.Task{
		Title: title, Description: "Manually authored implementation " + title, Acceptance: "Demonstrate the requested existing feature",
		Tool: "codex", AllowedPaths: []string{"src/" + title + ".txt"}, RequirementIDs: requirements,
		BudgetSeconds: budget, MaxRunSeconds: 30, MaxRepairs: 1, MaxRetries: 1,
	})
	task := decodeTest[domain.Task](t, raw, err)
	if task.State != "draft" || task.ApprovedVersion != 0 || task.LeaderApproval != nil {
		t.Fatal("manual creation already granted authority", task)
	}
	return task
}
func draftSelection(t domain.Task) domain.DraftApprovalRequestTarget {
	return domain.DraftApprovalRequestTarget{TaskID: t.ID, ExpectedVersion: t.Version, ExpectedAuthorizationVersion: t.AuthorizationVersion}
}
func approvalProposal(target domain.DraftApprovalTarget, decision string) domain.DraftTaskApprovalProposal {
	return domain.DraftTaskApprovalProposal{TaskID: target.TaskID, ExpectedVersion: target.TaskVersion, ExpectedAuthorizationVersion: target.AuthorizationVersion,
		ContractDigest: target.ContractDigest, Decision: decision, Reason: "I evaluated the exact authored scope, dependency contract and acceptance against authorized goal"}
}
func emptyOrdinaryPlan(result domain.LeaderResult) domain.LeaderResult {
	result.Tasks = []domain.TaskProposal{}
	return result
}
func scheduleDraftApproval(t *testing.T, f *serviceFixture, d domain.PlanningDocument, tasks ...domain.Task) domain.PlanningRun {
	t.Helper()
	in := domain.PlanningMessageRequest{ExpectedVersion: d.Version, Text: "Leader: explicitly evaluate these existing drafts"}
	for _, task := range tasks {
		in.DraftApprovalTargets = append(in.DraftApprovalTargets, draftSelection(task))
	}
	raw, err := f.s.SchedulePlanning(context.Background(), f.owner, ID("draft-assessment_"), in)
	return decodeTest[domain.PlanningRun](t, raw, err)
}
func readApprovalPrompt(t *testing.T, dir, prompt string) ([]domain.DraftApprovalTarget, []byte) {
	t.Helper()
	at := strings.LastIndex(prompt, " Input: ")
	if at < 0 {
		t.Fatal("missing actual Leader prompt facts")
	}
	var facts planningFacts
	if err := json.Unmarshal([]byte(prompt[at+len(" Input: "):]), &facts); err != nil {
		t.Fatal(err)
	}
	material, err := os.ReadFile(filepath.Join(dir, "context", "tasks.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return facts.DraftApprovalTargets, material
}
func TestManualDraftLeaderApprovalUsesRealExistingEvaluationAndExactContract(t *testing.T) {
	for _, explicit := range []bool{true, false} {
		t.Run(map[bool]string{true: "explicit_owner_evaluate", false: "existing_normal_evaluate"}[explicit], func(t *testing.T) {
			ctx := context.Background()
			f, d, result := planningFixture(t, true)
			task := manualApprovalDraft(t, f, result.Tasks[0].RequirementIDs, "manual-source", 100)
			var r domain.PlanningRun
			if explicit {
				r = scheduleDraftApproval(t, f, d, task)
			} else {
				r = scheduleTest(t, f, d, "ordinary-with-draft")
			}
			var calls int
			executor := planningExecFunc(func(_ context.Context, dir, prompt string) (PlanningOutcome, error) {
				calls++
				targets, material := readApprovalPrompt(t, dir, prompt)
				if len(targets) != 1 || targets[0] != draftTarget(task) || !strings.Contains(string(material), task.Description) || !strings.Contains(string(material), task.Acceptance) {
					t.Fatal("actual Leader context lost fixed draft contract", targets)
				}
				got := emptyOrdinaryPlan(result)
				got.TaskApprovals = []domain.DraftTaskApprovalProposal{approvalProposal(targets[0], "approve")}
				b, _ := json.Marshal(got)
				return PlanningOutcome{Output: string(b), TreeStopped: true, SessionID: "fixture-draft-approval", ElapsedSeconds: 1}, nil
			})
			worker := &PlanningWorker{Service: f.s, Executor: executor}
			if err := worker.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			snapshot := f.snapshot(t)
			approved := requirementTask(t, f, task.ID)
			if calls != 1 || len(snapshot.PlanningRuns) != 1 || len(snapshot.Tasks) != 2 || len(snapshot.Runs) != 0 ||
				approved.State != "ready" || approved.Version != task.Version+1 || approved.ApprovedVersion != approved.Version || approved.AuthorizationVersion != task.AuthorizationVersion ||
				approved.LeaderApproval == nil || !approved.LeaderApproval.EvaluatedDraft || approved.LeaderApproval.PlanningRunID != r.ID ||
				!strings.Contains(approved.LeaderApproval.Reason, "I evaluated the exact authored scope") ||
				!reflect.DeepEqual(approved.AllowedPaths, task.AllowedPaths) || approved.Description != task.Description || approved.Acceptance != task.Acceptance ||
				approved.GoalVersion != d.Version || approved.BaselineVersion == 0 || !containsPaths(snapshot.PlanningRuns[0].TaskIDs, []string{task.ID}) {
				t.Fatal("actual same draft not approved exactly once", approved, snapshot.PlanningRuns)
			}
			if err := worker.apply(ctx, r.ID); err != nil {
				t.Fatal(err)
			}
			if after := requirementTask(t, f, task.ID); !reflect.DeepEqual(after, approved) {
				t.Fatal("duplicate apply changed task")
			}
			a := f.claim(t, "approved-manual-draft")
			if a == nil || a.Task.ID != task.ID {
				t.Fatal("evaluated manual draft did not enter actual existing claim path", a)
			}
		})
	}
}

func TestManualDraftLeaderApprovalDoesNotTrustMissingRejectedStaleOrForgedDecisions(t *testing.T) {
	for _, scenario := range []string{"legacy_missing", "defer", "stale_draft", "revoked_switch", "wrong_digest", "unknown_task", "duplicate", "explicit_new_task", "ordinary_duplicate"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			f, d, result := planningFixture(t, true)
			task := manualApprovalDraft(t, f, result.Tasks[0].RequirementIDs, "authored", 100)
			var r domain.PlanningRun
			if scenario == "ordinary_duplicate" {
				r = scheduleTest(t, f, d, "ordinary-draft-review")
			} else {
				r = scheduleDraftApproval(t, f, d, task)
			}
			calls := 0
			executor := planningExecFunc(func(_ context.Context, dir, prompt string) (PlanningOutcome, error) {
				calls++
				targets, _ := readApprovalPrompt(t, dir, prompt)
				if len(targets) != 1 || targets[0] != draftTarget(task) {
					t.Fatal("missing exact target", targets)
				}
				got := emptyOrdinaryPlan(result)
				q := approvalProposal(targets[0], "approve")
				switch scenario {
				case "legacy_missing": // an older Leader response has no authority to approve
				case "defer":
					q.Decision = "defer"
					got.TaskApprovals = []domain.DraftTaskApprovalProposal{q}
				case "stale_draft":
					if _, err := f.s.BindTaskRouting(ctx, f.owner, "change-during-review", task.ID, domain.TaskRoutingRequest{ExpectedVersion: task.Version, DevelopmentNodeID: f.node.NodeID, Reason: "owner changed responsible node"}); err != nil {
						t.Fatal(err)
					}
					got.TaskApprovals = []domain.DraftTaskApprovalProposal{q}
				case "revoked_switch":
					setLeaderTaskApproval(t, f, "disable-running", false)
					got.TaskApprovals = []domain.DraftTaskApprovalProposal{q}
				case "wrong_digest":
					q.ContractDigest = strings.Repeat("a", 64)
					got.TaskApprovals = []domain.DraftTaskApprovalProposal{q}
				case "unknown_task":
					q.TaskID = f.task.ID
					got.TaskApprovals = []domain.DraftTaskApprovalProposal{q}
				case "duplicate":
					got.TaskApprovals = []domain.DraftTaskApprovalProposal{q, q}
				case "explicit_new_task":
					got.TaskApprovals = []domain.DraftTaskApprovalProposal{q}
					got.Tasks = result.Tasks
				case "ordinary_duplicate":
					got.TaskApprovals = []domain.DraftTaskApprovalProposal{q}
					duplicate := taskProposal(task)
					duplicate.Key = "fake-replacement"
					duplicate.Dependencies, duplicate.HotResources = []string{}, []string{}
					got.Tasks = []domain.TaskProposal{duplicate}
				}
				b, _ := json.Marshal(got)
				return PlanningOutcome{Output: string(b), TreeStopped: true, ElapsedSeconds: 1}, nil
			})
			if err := (&PlanningWorker{Service: f.s, Executor: executor}).Tick(ctx); err != nil {
				t.Fatal(err)
			}
			snap := f.snapshot(t)
			after := requirementTask(t, f, task.ID)
			if calls != 1 || after.State != "draft" || after.ApprovedVersion != 0 || after.LeaderApproval != nil || len(snap.Tasks) != 2 || len(snap.Runs) != 0 {
				t.Fatal("unsafe/legacy decision approved or created replacement", scenario, after, snap.Tasks)
			}
			var settled domain.PlanningRun
			for _, run := range snap.PlanningRuns {
				if run.ID == r.ID {
					settled = run
				}
			}
			if scenario == "wrong_digest" || scenario == "unknown_task" || scenario == "duplicate" || scenario == "explicit_new_task" || scenario == "ordinary_duplicate" {
				if settled.State != "blocked" {
					t.Fatal("invalid decision did not fail plan", settled)
				}
			}
		})
	}
}

func TestExplicitManualDraftApprovalNeverStartsStaleSelectionOrDisabledPolicy(t *testing.T) {
	for _, scenario := range []string{"disabled", "stale_before_start", "outside_goal", "paused"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			f, d, result := planningFixture(t, true)
			reqIDs := result.Tasks[0].RequirementIDs
			if scenario == "outside_goal" {
				b, e := f.s.SubmitRequirement(ctx, f.node, "outside-goal", domain.RequirementProposal{Title: "Unadmitted", Body: "Another feature"})
				reqIDs = []string{decodeTest[domain.Requirement](t, b, e).ID}
			}
			task := manualApprovalDraft(t, f, reqIDs, "selected", 100)
			if scenario == "disabled" {
				setLeaderTaskApproval(t, f, "disable", false)
			}
			if scenario == "paused" {
				p := f.snapshot(t).Project
				if _, err := f.s.ProjectAction(ctx, f.owner, "pause-draft-eval", "pause", domain.VersionRequest{ExpectedVersion: p.Version}); err != nil {
					t.Fatal(err)
				}
			}
			raw, err := f.s.SchedulePlanning(ctx, f.owner, "explicit-evaluate", domain.PlanningMessageRequest{ExpectedVersion: d.Version, DraftApprovalTargets: []domain.DraftApprovalRequestTarget{draftSelection(task)}})
			if scenario != "stale_before_start" {
				if err == nil {
					t.Fatal("unauthorized target queued", scenario)
				}
				return
			}
			r := decodeTest[domain.PlanningRun](t, raw, err)
			if _, err = f.s.BindTaskRouting(ctx, f.owner, "change-before-start", task.ID, domain.TaskRoutingRequest{ExpectedVersion: task.Version, DevelopmentNodeID: f.node.NodeID, Reason: "new owner choice"}); err != nil {
				t.Fatal(err)
			}
			worker := &PlanningWorker{Service: f.s, Executor: planningExecFunc(func(context.Context, string, string) (PlanningOutcome, error) {
				t.Fatal("stale explicit selection consumed Leader run")
				return PlanningOutcome{}, nil
			})}
			if err = worker.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			for _, run := range f.snapshot(t).PlanningRuns {
				if run.ID == r.ID && (run.State != "stale" || run.GrantSeconds != 0) {
					t.Fatal("stale target not stopped before reserve", run)
				}
			}
		})
	}
}

func TestManualDraftLeaderApprovalCannotOverallocateGoal(t *testing.T) {
	ctx := context.Background()
	f, d, result := planningFixture(t, true)
	settings := f.snapshot(t).Automation
	if !settings.EnforceTimeLimits {
		t.Fatal("fixture must enforce cumulative budget")
	}
	one := manualApprovalDraft(t, f, result.Tasks[0].RequirementIDs, "large-one", 6000)
	two := manualApprovalDraft(t, f, result.Tasks[0].RequirementIDs, "large-two", 6000)
	_ = scheduleDraftApproval(t, f, d, one, two)
	executor := planningExecFunc(func(_ context.Context, dir, prompt string) (PlanningOutcome, error) {
		targets, _ := readApprovalPrompt(t, dir, prompt)
		if len(targets) != 2 {
			t.Fatal("missing exact targets")
		}
		got := emptyOrdinaryPlan(result)
		for _, target := range targets {
			got.TaskApprovals = append(got.TaskApprovals, approvalProposal(target, "approve"))
		}
		b, _ := json.Marshal(got)
		return PlanningOutcome{Output: string(b), TreeStopped: true, ElapsedSeconds: 1}, nil
	})
	if err := (&PlanningWorker{Service: f.s, Executor: executor}).Tick(ctx); err != nil {
		t.Fatal(err)
	}
	approved := 0
	for _, task := range []domain.Task{requirementTask(t, f, one.ID), requirementTask(t, f, two.ID)} {
		if task.State == "ready" && task.LeaderApproval != nil {
			approved++
		} else if task.State != "draft" || task.ApprovedVersion != 0 {
			t.Fatal("budget rejected task changed authority", task)
		}
	}
	if approved != 1 {
		t.Fatal("whole approved allowance exceeds authorized goal or valid task withheld", approved)
	}
}

func TestManualDraftLeaderApprovalCannotIgnoreMissingTrustedCheckInputs(t *testing.T) {
	ctx := context.Background()
	f, d, result := planningFixture(t, true)
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		p.Checks[0].RequiredPaths = []string{"src/not-present.txt"}
		return tx.Put("project", p.ID, p)
	}); err != nil {
		t.Fatal(err)
	}
	seedCurrentPolicyBaseline(t, f.s)
	task := manualApprovalDraft(t, f, result.Tasks[0].RequirementIDs, "no-check-input", 100)
	scheduleDraftApproval(t, f, d, task)
	executor := planningExecFunc(func(_ context.Context, dir, prompt string) (PlanningOutcome, error) {
		targets, _ := readApprovalPrompt(t, dir, prompt)
		got := emptyOrdinaryPlan(result)
		got.TaskApprovals = []domain.DraftTaskApprovalProposal{approvalProposal(targets[0], "approve")}
		b, _ := json.Marshal(got)
		return PlanningOutcome{Output: string(b), TreeStopped: true, ElapsedSeconds: 1}, nil
	})
	if err := (&PlanningWorker{Service: f.s, Executor: executor}).Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if after := requirementTask(t, f, task.ID); after.State != "draft" || after.ApprovedVersion != 0 || after.LeaderApproval != nil {
		t.Fatal("Leader approval bypassed missing check inputs", after)
	}
}
