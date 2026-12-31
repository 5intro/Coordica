package app

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func setLeaderTaskApproval(t *testing.T, f *serviceFixture, key string, value bool) domain.AutomationSettings {
	t.Helper()
	settings := f.snapshot(t).Automation
	raw, err := f.s.ConfigureTaskApprovalAutomation(context.Background(), f.owner, key, domain.TaskApprovalAutomationRequest{ExpectedVersion: settings.Version, Enabled: &value})
	return decodeTest[domain.AutomationSettings](t, raw, err)
}

func masterWithoutDelegatedApproval(t *testing.T) (*serviceFixture, domain.PlanningDocument, domain.LeaderResult) {
	t.Helper()
	f, d, result := planningFixture(t, false)
	settings := f.snapshot(t).Automation
	if settings.AutoApproveTasks {
		t.Fatal("new/legacy automation unexpectedly enables approval")
	}
	settings.Enabled = true
	settings.AutoApproveTasks = true // Ordinary settings write must not grant approval authority.
	raw, err := f.s.ConfigureAutomation(context.Background(), f.owner, "master-only", domain.AutomationRequest{ExpectedVersion: settings.Version, Settings: settings})
	got := decodeTest[domain.AutomationSettings](t, raw, err)
	if !got.Enabled || got.AutoApproveTasks {
		t.Fatal("ordinary settings write changed independent delegation", got)
	}
	return f, d, result
}

func generatedLeaderTask(t *testing.T, f *serviceFixture) domain.Task {
	t.Helper()
	for _, task := range f.snapshot(t).Tasks {
		if task.ID != f.task.ID {
			return task
		}
	}
	t.Fatal("Leader task missing")
	return domain.Task{}
}

func TestLeaderApprovalDisabledByDefaultAndManualApprovalPreserved(t *testing.T) {
	ctx := context.Background()
	f, d, result := masterWithoutDelegatedApproval(t)
	scheduleTest(t, f, d, "legacy-master-enabled")
	if err := (&PlanningWorker{Service: f.s, Executor: resultExecutor(result)}).Tick(ctx); err != nil {
		t.Fatal(err)
	}
	task := generatedLeaderTask(t, f)
	if task.State != "draft" || task.ApprovedVersion != 0 || task.LeaderApproval != nil || f.claim(t, "not-delegated") != nil {
		t.Fatal("old master automation silently granted new work", task)
	}
	raw, err := f.s.TaskAction(ctx, f.owner, "manual-approve", task.ID, "approve", domain.VersionRequest{ExpectedVersion: task.Version})
	approved := decodeTest[domain.Task](t, raw, err)
	if approved.State != "ready" || approved.LeaderApproval != nil || approved.ApprovedVersion != approved.Version {
		t.Fatal("manual approval mislabeled or broken", approved)
	}
	if assignment := f.claim(t, "manual-claim"); assignment == nil || assignment.Task.ID != task.ID {
		t.Fatal("manual approved task did not dispatch")
	}
}

func TestLeaderApprovalExactReceiptAndDisableDoesNotRevoke(t *testing.T) {
	ctx := context.Background()
	f, d, result := masterWithoutDelegatedApproval(t)
	settings := setLeaderTaskApproval(t, f, "enable-delegation", true)
	if !settings.AutoApproveTasks {
		t.Fatal("not enabled")
	}
	r := scheduleTest(t, f, d, "fresh-leader-approval")
	if err := (&PlanningWorker{Service: f.s, Executor: resultExecutor(result)}).Tick(ctx); err != nil {
		t.Fatal(err)
	}
	snap := f.snapshot(t)
	task := generatedLeaderTask(t, f)
	if len(snap.Runs) != 0 || task.State != "ready" || task.ApprovedVersion != task.Version || task.LeaderApproval == nil {
		t.Fatal("approval did not create a ready contract only", task)
	}
	proof := task.LeaderApproval
	var source domain.PlanningRun
	if err := f.s.DB.View(ctx, func(tx *store.Tx) error {
		if err := tx.Get("planning_run", r.ID, &source); err != nil {
			return err
		}
		var stored domain.LeaderTaskApproval
		if err := tx.Get("leader_task_approval", task.ID+":1", &stored); err != nil {
			return err
		}
		if !reflect.DeepEqual(stored, *proof) {
			t.Fatal("immutable approval receipt mismatch", stored, *proof)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if source.State != "succeeded" || !source.TreeStopped || !source.Settled || proof.PlanningRunID != source.ID || proof.PlanningGeneration != source.Generation ||
		proof.AutomationVersion != settings.Version || proof.PolicyVersion != snap.Project.PolicyVersion || proof.TestPolicyVersion != snap.Project.TestPolicyVersion || proof.PolicyDigest != source.ApprovalPolicyDigest || proof.TaskVersion != task.Version || proof.AuthorizationVersion != task.AuthorizationVersion ||
		proof.BaselineVersion != task.BaselineVersion || proof.BaselineDigest != task.BaselineDigest || proof.GoalVersion != task.GoalVersion || proof.GoalAuthorizationVersion != task.GoalAuthorizationVersion || proof.Reason == "" {
		t.Fatal("approval receipt does not match exact real plan/task contract", proof, source)
	}
	found := false
	for _, event := range snap.Events {
		if event.Kind == "task.leader_approved" && event.ObjectID == task.ID {
			if event.Actor != "leader" || !strings.Contains(event.Detail, source.ID) {
				t.Fatal("approval spoofed Owner or lost source", event)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("missing audit event")
	}
	assignment := f.claim(t, "delegated-claim")
	if assignment == nil || assignment.Task.ID != task.ID {
		t.Fatal("approved task could not claim")
	}
	setLeaderTaskApproval(t, f, "disable-future", false)
	heartbeat, err := f.s.Heartbeat(ctx, f.node, assignment.Run.ID, domain.HeartbeatRequest{Generation: assignment.Run.Generation})
	if err != nil || heartbeat.Cancel {
		t.Fatal("disabling future delegation revoked prior grant", heartbeat, err)
	}
	if got := generatedLeaderTask(t, f); got.LeaderApproval == nil || !reflect.DeepEqual(got.LeaderApproval, proof) {
		t.Fatal("historical approval receipt changed")
	}
}

func TestLeaderApprovalOnlyFreshStoppedResultWithCurrentSwitch(t *testing.T) {
	for _, test := range []string{"disable-during-run", "enable-during-run", "paused", "missing", "major", "protected", "check-policy-changed"} {
		t.Run(test, func(t *testing.T) {
			ctx := context.Background()
			f, d, result := masterWithoutDelegatedApproval(t)
			if test != "enable-during-run" {
				setLeaderTaskApproval(t, f, "enable", true)
			}
			switch test {
			case "missing":
				result.Ready = false
				result.MissingItems = []string{"clarification"}
			case "major":
				result.MajorDecisions = []domain.MajorDecisionProposal{{Kind: "architecture", Evidence: "Requires Owner decision", Actions: []string{"dismiss", "edit_goal"}}}
			case "protected":
				result.Tasks[0].Paths = []string{"src/private/**"}
				if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
					p, e := getProject(tx)
					if e != nil {
						return e
					}
					p.ProtectedPaths = append(p.ProtectedPaths, "src/private/**")
					return tx.Put("project", p.ID, p)
				}); err != nil {
					t.Fatal(err)
				}
				seedCurrentPolicyBaseline(t, f.s)
			}
			scheduleTest(t, f, d, "approval-race")
			executor := planningExecFunc(func(context.Context, string, string) (PlanningOutcome, error) {
				switch test {
				case "disable-during-run":
					setLeaderTaskApproval(t, f, "disable-running", false)
				case "enable-during-run":
					setLeaderTaskApproval(t, f, "enable-running", true)
				case "check-policy-changed":
					if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
						p, e := getProject(tx)
						if e != nil {
							return e
						}
						p.TestPolicyVersion++
						return tx.Put("project", p.ID, p)
					}); err != nil {
						t.Fatal(err)
					}
				case "paused":
					p := f.snapshot(t).Project
					if _, err := f.s.ProjectAction(ctx, f.owner, "pause-active-leader", "pause", domain.VersionRequest{ExpectedVersion: p.Version}); err != nil {
						t.Fatal(err)
					}
				}
				b, _ := json.Marshal(result)
				return PlanningOutcome{Output: string(b), TreeStopped: true, SessionID: "fixture-stopped", ElapsedSeconds: 1}, nil
			})
			if err := (&PlanningWorker{Service: f.s, Executor: executor}).Tick(ctx); err != nil {
				t.Fatal(err)
			}
			snap := f.snapshot(t)
			for _, task := range snap.Tasks {
				if task.ID != f.task.ID && (task.State != "draft" || task.ApprovedVersion != 0 || task.LeaderApproval != nil) {
					t.Fatal("unsafe/incomplete/stale approval", task)
				}
			}
			if test == "paused" && !snap.Project.Paused {
				t.Fatal("delegation resumed paused project")
			}
			if test == "protected" && len(snap.Tasks) != 1 {
				t.Fatal("protected proposal materialized")
			}
		})
	}
}

func TestLeaderApprovalReevaluatesOnlyUnchangedMappedDraft(t *testing.T) {
	ctx := context.Background()
	f, d, result := masterWithoutDelegatedApproval(t)
	scheduleTest(t, f, d, "original-draft")
	w := &PlanningWorker{Service: f.s, Executor: resultExecutor(result)}
	if err := w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	original := generatedLeaderTask(t, f)
	setLeaderTaskApproval(t, f, "enable-after-draft", true)
	if task := generatedLeaderTask(t, f); task.State != "draft" || task.LeaderApproval != nil {
		t.Fatal("enabling switch retroactively approved task")
	}
	scheduleTest(t, f, d, "fresh-evaluation")
	if err := w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	approved := generatedLeaderTask(t, f)
	if approved.ID != original.ID || approved.State != "ready" || approved.ApprovedVersion != original.Version+1 ||
		approved.AuthorizationVersion != original.AuthorizationVersion || approved.LeaderApproval == nil || len(f.snapshot(t).Tasks) != 2 {
		t.Fatal("fresh unchanged mapping did not approve original exact draft", approved)
	}
	if err := w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if task := generatedLeaderTask(t, f); !reflect.DeepEqual(task, approved) {
		t.Fatal("replay approved again")
	}
}

func TestLeaderApprovalSwitchOwnerExplicitVersionedReplay(t *testing.T) {
	ctx := context.Background()
	f, _, _ := masterWithoutDelegatedApproval(t)
	settings := f.snapshot(t).Automation
	enable := true
	req := domain.TaskApprovalAutomationRequest{ExpectedVersion: settings.Version, Enabled: &enable}
	if _, err := f.s.ConfigureTaskApprovalAutomation(ctx, f.node, "runner-switch", req); err == nil {
		t.Fatal("node granted delegation")
	}
	if _, err := f.s.ConfigureTaskApprovalAutomation(ctx, f.owner, "missing-choice", domain.TaskApprovalAutomationRequest{ExpectedVersion: settings.Version}); err == nil {
		t.Fatal("missing explicit choice accepted")
	}
	raw, err := f.s.ConfigureTaskApprovalAutomation(ctx, f.owner, "switch", req)
	first := decodeTest[domain.AutomationSettings](t, raw, err)
	raw, err = f.s.ConfigureTaskApprovalAutomation(ctx, f.owner, "switch", req)
	second := decodeTest[domain.AutomationSettings](t, raw, err)
	if !reflect.DeepEqual(first, second) || first.Version != settings.Version+1 {
		t.Fatal("switch replay changed policy", first, second)
	}
	disable := false
	if _, err = f.s.ConfigureTaskApprovalAutomation(ctx, f.owner, "stale-other", domain.TaskApprovalAutomationRequest{ExpectedVersion: settings.Version, Enabled: &disable}); err == nil {
		t.Fatal("stale toggle accepted")
	}
	ordinary := first
	ordinary.AutoApproveTasks = false
	raw, err = f.s.ConfigureAutomation(ctx, f.owner, "old-settings-client", domain.AutomationRequest{ExpectedVersion: first.Version, Settings: ordinary})
	actual := decodeTest[domain.AutomationSettings](t, raw, err)
	if !actual.AutoApproveTasks {
		t.Fatal("ordinary legacy config cleared independent delegation")
	}
}

func TestLeaderApprovalRequirementFollowupRespectsSeparateSwitch(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "manual", true: "delegated"}[enabled], func(t *testing.T) {
			ctx := context.Background()
			f, r, source := requirementFixture(t)
			if f.claim(t, "existing-approved-source") == nil {
				t.Fatal("original grant")
			}
			source = requirementTask(t, f, source.ID)
			setLeaderTaskApproval(t, f, "followup-delegation", enabled)
			raw, err := f.s.CreateRequirement(ctx, f.owner, "new-addition", domain.Requirement{Title: "Add related feature", Body: "New requirement"})
			added := decodeTest[domain.Requirement](t, raw, err)
			q := taskProposal(source)
			q.Key, q.Title, q.Objective = "new-dependency", "Follow-up", "Implement related feature"
			q.RequirementIDs = []string{r.ID, added.ID}
			q.Dependencies = []string{source.ID}
			plan := emptyRequirementPlan()
			plan.Tasks = []domain.RequirementNewTask{{Proposal: q, RelatedTaskIDs: []string{source.ID}}}
			runRequirementPlan(t, f, plan)
			var follow domain.Task
			for _, task := range f.snapshot(t).Tasks {
				if task.ID != f.task.ID && task.ID != source.ID {
					follow = task
				}
			}
			if follow.ID == "" || requirementDetail(t, f, added.ID).Changes[0].State != "applied" {
				t.Fatal("missing valid requirement-derived contract")
			}
			if enabled {
				if follow.State != "ready" || follow.LeaderApproval == nil || follow.ApprovedVersion != follow.Version {
					t.Fatal("fresh stopped requirement plan not delegated", follow)
				}
			} else if follow.State != "draft" || follow.LeaderApproval != nil || follow.ApprovedVersion != 0 {
				t.Fatal("requirement followup bypassed off switch", follow)
			}
			if f.claim(t, "dependency-still-running") != nil {
				t.Fatal("task approval bypassed dependency")
			}
			if !reflect.DeepEqual(source, requirementTask(t, f, source.ID)) {
				t.Fatal("setting changed original live grant")
			}
		})
	}
}

func TestLeaderApprovalFailureFollowupRemainsDraftWithoutDelegation(t *testing.T) {
	f, source := failureFixture(t)
	setLeaderTaskApproval(t, f, "no-failure-auto", false)
	// A changed automation version requires the next genuine assessment.
	got := runRecovery(t, f, followupPlan(source))
	if got.State != "waiting_followup" || got.FollowupTaskID == "" {
		t.Fatal("valid follow-up not created", got)
	}
	follow := requirementTask(t, f, got.FollowupTaskID)
	if follow.State != "draft" || follow.ApprovedVersion != 0 || follow.LeaderApproval != nil || f.claim(t, "no-followup-auto") != nil {
		t.Fatal("failure followup bypassed off switch", follow)
	}
}

func TestLeaderApprovalDefaultProgressManagedTaskHasNoLifetimeDeadline(t *testing.T) {
	ctx := context.Background()
	f, d, result := masterWithoutDelegatedApproval(t)
	settings := f.snapshot(t).Automation
	settings.EnforceTimeLimits = false
	raw, err := f.s.ConfigureAutomation(ctx, f.owner, "progress-mode", domain.AutomationRequest{ExpectedVersion: settings.Version, Settings: settings})
	_ = decodeTest[domain.AutomationSettings](t, raw, err)
	setLeaderTaskApproval(t, f, "progress-delegate", true)
	// This is the exact default generated by the actual planning prompt.
	result.Tasks[0].BudgetSeconds, result.Tasks[0].MaxRunSeconds = 0, 0
	scheduleTest(t, f, d, "progress-plan")
	if err := (&PlanningWorker{Service: f.s, Executor: resultExecutor(result)}).Tick(ctx); err != nil {
		t.Fatal(err)
	}
	task := generatedLeaderTask(t, f)
	if task.State != "ready" || task.ApprovedVersion == 0 || task.LeaderApproval == nil {
		t.Fatal("default valid optional time settings prevented delegated approval", task)
	}
	if old := f.claim(t, "legacy-no-progress"); old != nil {
		t.Fatal("old Runner acquired unsupported deadline-free grant")
	}
	got := progressClaim(t, f, "actual-progress-claim")
	if got == nil || got.Task.ID != task.ID || !domain.ProgressManaged(got.Run) || got.Run.ProgressCheckSeconds <= 0 || got.Run.GrantSeconds != 0 || got.Run.LeaseUntil.IsZero() || got.Task.ReservedSeconds != 0 {
		t.Fatal("delegation did not use existing bounded renewable progress contract", got)
	}
}
