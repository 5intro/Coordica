package app

import (
	"encoding/json"
	"sort"

	"coordica/internal/domain"
	"coordica/internal/store"
)

const maxDraftApprovalTargets = 100

func draftContractDigest(t domain.Task) string {
	raw, _ := json.Marshal(t)
	return Hash(string(raw))
}
func draftTarget(t domain.Task) domain.DraftApprovalTarget {
	return domain.DraftApprovalTarget{TaskID: t.ID, TaskVersion: t.Version, AuthorizationVersion: t.AuthorizationVersion, ContractDigest: draftContractDigest(t)}
}
func exactDraftTarget(t domain.Task, target domain.DraftApprovalTarget) bool {
	return t.ID == target.TaskID && t.Version == target.TaskVersion && t.AuthorizationVersion == target.AuthorizationVersion && draftContractDigest(t) == target.ContractDigest
}

// The task is never changed by this test. A new manual draft may bind to the
// current Owner-authorized goal and baseline at approval; a task already bound
// to another goal/baseline must be manually reauthorized instead.
func eligibleDraftApprovalTarget(tx *store.Tx, t domain.Task, d domain.PlanningDocument) bool {
	if t.ID == "" || t.Version < 1 || t.AuthorizationVersion < 1 || t.State != "draft" || t.HoldReason != "" ||
		t.ApprovedVersion != 0 || t.Generation != 0 || t.CurrentRunID != "" || t.CurrentCandidateID != "" ||
		t.UsedSeconds != 0 || t.ReservedSeconds != 0 || t.Repairs != 0 || t.Retries != 0 || t.ScopeContinuation != nil ||
		t.CodexPilotNodeID != "" || t.Verification != nil || t.LeaderApproval != nil ||
		domain.ValidateTask(t) != nil || len(t.RequirementIDs) == 0 || d.ApprovedVersion != d.Version ||
		d.ApprovedAuthorizationVersion != d.AuthorizationVersion || len(documentMissing(d)) != 0 {
		return false
	}
	if t.GoalVersion != 0 && (t.GoalVersion != d.Version || t.GoalAuthorizationVersion != d.AuthorizationVersion) {
		return false
	}
	if t.BaselineVersion != 0 && baselineGate(tx, &t, false) != nil {
		return false
	}
	if baselineGate(tx, &t, true) != nil || validateTaskScope(tx, t.AllowedPaths) != nil || requirementTaskGate(tx, t) != nil {
		return false
	}
	for _, id := range t.RequirementIDs {
		if !goalAllowsRequirement(tx, d, id) {
			return false
		}
	}
	return true
}

func selectExplicitDraftApprovalTargets(tx *store.Tx, r *domain.PlanningRun, d domain.PlanningDocument, settings domain.AutomationSettings, requests []domain.DraftApprovalRequestTarget) error {
	if len(requests) == 0 {
		return nil
	}
	if len(requests) > maxDraftApprovalTargets {
		return domain.Fail("invalid_input", "too many draft approval targets")
	}
	p, err := getProject(tx)
	if err != nil {
		return err
	}
	if !settings.Enabled || !settings.AutoApproveTasks || p.Paused {
		return domain.Fail("conflict", "enable delegated task approval and resume project before selecting drafts")
	}
	seen := map[string]bool{}
	for _, request := range requests {
		if request.TaskID == "" || seen[request.TaskID] || request.ExpectedVersion < 1 || request.ExpectedAuthorizationVersion < 1 {
			return domain.Fail("invalid_input", "distinct exact draft versions required")
		}
		seen[request.TaskID] = true
		var task domain.Task
		if err = tx.Get("task", request.TaskID, &task); err != nil {
			return err
		}
		if task.Version != request.ExpectedVersion || task.AuthorizationVersion != request.ExpectedAuthorizationVersion || !eligibleDraftApprovalTarget(tx, task, d) {
			return domain.Fail("conflict", "selected draft changed or cannot be evaluated under current authorized goal")
		}
		r.DraftApprovalTargets = append(r.DraftApprovalTargets, draftTarget(task))
	}
	r.DraftApprovalExplicit = true
	return nil
}

// Pin the task inputs before starting the real existing Leader execution.
// Explicit selections that became stale are not sent to the model at all.
func pinDraftApprovalTargets(tx *store.Tx, r *domain.PlanningRun, d domain.PlanningDocument, settings domain.AutomationSettings) (bool, error) {
	if r.Purpose != "" || r.ScopeRequestID != "" || r.RequirementChangeID != "" || r.FailureAssessmentID != "" {
		return true, nil
	}
	enabled := settings.Enabled && settings.AutoApproveTasks && settings.Version == r.AutomationVersion
	if r.DraftApprovalExplicit {
		if !enabled || len(r.DraftApprovalTargets) == 0 {
			return false, nil
		}
		for _, target := range r.DraftApprovalTargets {
			var task domain.Task
			if err := tx.Get("task", target.TaskID, &task); err != nil {
				return false, err
			}
			if !exactDraftTarget(task, target) || !eligibleDraftApprovalTarget(tx, task, d) {
				return false, nil
			}
		}
		return true, nil
	}
	r.DraftApprovalTargets = nil
	if !enabled {
		return true, nil
	}
	tasks, err := store.List[domain.Task](tx, "task")
	if err != nil {
		return false, err
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].ID < tasks[j].ID })
	for _, task := range tasks {
		if eligibleDraftApprovalTarget(tx, task, d) {
			r.DraftApprovalTargets = append(r.DraftApprovalTargets, draftTarget(task))
			if len(r.DraftApprovalTargets) == maxDraftApprovalTargets {
				break
			}
		}
	}
	return true, nil
}
