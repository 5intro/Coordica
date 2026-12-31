package app

import (
	"errors"
	"fmt"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func validateDraftApprovalResult(r domain.PlanningRun, result domain.LeaderResult) error {
	if r.DraftApprovalExplicit && (len(result.Tasks) > 0 || len(result.Scopes) > 0) {
		return domain.Fail("invalid_plan", "explicit draft assessment cannot create work or change scope")
	}
	if len(result.TaskApprovals) > maxDraftApprovalTargets {
		return domain.Fail("invalid_plan", "too many draft decisions")
	}
	targets := map[string]domain.DraftApprovalTarget{}
	for _, target := range r.DraftApprovalTargets {
		targets[target.TaskID] = target
	}
	seen := map[string]bool{}
	for _, proposal := range result.TaskApprovals {
		target, ok := targets[proposal.TaskID]
		if !ok || seen[proposal.TaskID] || proposal.ExpectedVersion != target.TaskVersion || proposal.ExpectedAuthorizationVersion != target.AuthorizationVersion ||
			proposal.ContractDigest != target.ContractDigest || !domain.ChatText(proposal.Reason, 4096, true) ||
			(proposal.Decision != "approve" && proposal.Decision != "defer") {
			return domain.Fail("invalid_plan", "draft decision must match exactly one pinned task version and contract, with approve/defer reason")
		}
		seen[proposal.TaskID] = true
	}
	return nil
}

func draftProposalDuplicatesTarget(r domain.PlanningRun, old, proposed domain.Task) bool {
	for _, target := range r.DraftApprovalTargets {
		if old.ID == target.TaskID {
			return sameTaskProposal(old, proposed) || (old.Description == proposed.Description && old.Acceptance == proposed.Acceptance &&
				sameStrings(old.RequirementIDs, proposed.RequirementIDs) && sameStrings(old.AllowedPaths, proposed.AllowedPaths))
		}
	}
	return false
}

// A new approval must fit all already allocated allowances, not just the
// current time reservation. A manual draft with no goal binding is new
// allocation; a previously bound draft is already counted.
func draftApprovalBudgetFits(tx *store.Tx, d domain.PlanningDocument, t domain.Task, settings domain.AutomationSettings) (bool, error) {
	if !settings.EnforceTimeLimits || d.BudgetSeconds <= 0 {
		return true, nil
	}
	tasks, err := store.List[domain.Task](tx, "task")
	if err != nil {
		return false, err
	}
	remaining := d.BudgetSeconds - d.UsedSeconds - d.ReservedSeconds
	for _, task := range tasks {
		if task.GoalVersion == d.Version && !domain.TaskFinished(task) {
			unspent := task.BudgetSeconds - task.UsedSeconds - task.ReservedSeconds
			if unspent > 0 {
				remaining -= unspent
			}
		}
	}
	if t.GoalVersion != d.Version {
		remaining -= t.BudgetSeconds - t.UsedSeconds - t.ReservedSeconds
	}
	return remaining >= 0, nil
}

func draftApprovalDependencyProposals(tx *store.Tx, t domain.Task, d domain.PlanningDocument) (map[string]domain.TaskProposal, error) {
	proposals := map[string]domain.TaskProposal{}
	visiting := map[string]bool{}
	visited := map[string]bool{}
	var visit func(domain.Task) error
	visit = func(task domain.Task) error {
		if visiting[task.ID] || len(visited)+len(visiting) > 1000 {
			return domain.Fail("invalid_plan", "draft dependency cycle or graph exceeds limit")
		}
		if visited[task.ID] {
			return nil
		}
		visiting[task.ID] = true
		// Only the actual target or already approved goal-bound dependencies
		// can supply missing check inputs; another unapproved draft's promised
		// output is not proof of an achievable acceptance.
		if task.ID == t.ID || task.ApprovedVersion > 0 && task.GoalVersion == d.Version && task.GoalAuthorizationVersion == d.AuthorizationVersion {
			proposals[task.ID] = domain.TaskProposal{Key: task.ID, Paths: task.AllowedPaths, Dependencies: task.Dependencies}
		}
		for _, id := range task.Dependencies {
			var dep domain.Task
			if err := tx.Get("task", id, &dep); err != nil {
				return err
			}
			if dep.State == "cancelled" {
				return domain.Fail("invalid_plan", "draft has cancelled dependency")
			}
			if err := visit(dep); err != nil {
				return err
			}
		}
		visiting[task.ID] = false
		visited[task.ID] = true
		return nil
	}
	if err := visit(t); err != nil {
		return nil, err
	}
	return proposals, nil
}

func draftApprovalInputsValid(tx *store.Tx, t domain.Task, d domain.PlanningDocument, p domain.Project) (bool, error) {
	proposals, err := draftApprovalDependencyProposals(tx, t, d)
	if err != nil {
		return false, nil
	}
	baseline, err := initialization(tx)
	if err != nil {
		return false, err
	}
	existing, err := store.List[domain.Task](tx, "task")
	if err != nil {
		return false, err
	}
	suites, err := store.List[domain.TestSuite](tx, "test_suite")
	if err != nil {
		return false, err
	}
	if err = validatePlanningCheckInputs(p.Checks, baseline, proposals, existing, suites...); err != nil {
		return false, nil
	}
	return true, nil
}

func (s *Service) draftApprovalDeferred(tx *store.Tx, r domain.PlanningRun, taskID, reason string) error {
	return s.audit(tx, Actor{ID: "leader"}, "task.leader_approval_deferred", taskID, fmt.Sprintf("planning_run=%s; %s", r.ID, reason))
}

// Apply decisions only to the exact stored drafts exposed to this real run.
// No model response can mint a replacement task, widen its contract, grant a
// principal, or approve on a stale Owner policy. Unjudged targets remain draft.
func (s *Service) applyDraftApprovals(tx *store.Tx, r *domain.PlanningRun, d domain.PlanningDocument, p domain.Project, settings domain.AutomationSettings, auto bool, proposals []domain.DraftTaskApprovalProposal) error {
	targets := map[string]domain.DraftApprovalTarget{}
	for _, target := range r.DraftApprovalTargets {
		targets[target.TaskID] = target
	}
	for _, proposal := range proposals {
		if proposal.Decision == "defer" {
			if err := s.draftApprovalDeferred(tx, *r, proposal.TaskID, proposal.Reason); err != nil {
				return err
			}
			continue
		}
		if !auto {
			if err := s.draftApprovalDeferred(tx, *r, proposal.TaskID, "Leader result is incomplete or delegated policy no longer authorizes"); err != nil {
				return err
			}
			continue
		}
		var task domain.Task
		if err := tx.Get("task", proposal.TaskID, &task); err != nil {
			if !errors.Is(err, domain.ErrNotFound) {
				return err
			}
			if err = s.draftApprovalDeferred(tx, *r, proposal.TaskID, "original draft no longer exists"); err != nil {
				return err
			}
			continue
		}
		if !exactDraftTarget(task, targets[proposal.TaskID]) || !eligibleDraftApprovalTarget(tx, task, d) {
			if err := s.draftApprovalDeferred(tx, *r, task.ID, "draft version, contract or authorization changed"); err != nil {
				return err
			}
			continue
		}
		fits, err := draftApprovalBudgetFits(tx, d, task, settings)
		if err != nil {
			return err
		}
		ready, err := draftApprovalInputsValid(tx, task, d, p)
		if err != nil {
			return err
		}
		if !fits || !ready {
			if err = s.draftApprovalDeferred(tx, *r, task.ID, "draft allowance, dependencies or check inputs not established"); err != nil {
				return err
			}
			continue
		}
		// Same bind/validation gate used by explicit Owner approval. The local
		// copy is not persisted unless delegation actually succeeds.
		if err = goalGate(tx, &task, true); err != nil {
			if err = s.draftApprovalDeferred(tx, *r, task.ID, "current Owner goal or baseline does not authorize draft"); err != nil {
				return err
			}
			continue
		}
		approved, err := s.recordLeaderTaskApproval(tx, *r, &task, p, true, false, proposal.Reason)
		if err != nil {
			return err
		}
		if approved {
			if err = tx.Put("task", task.ID, task); err != nil {
				return err
			}
			if !containsPaths(r.TaskIDs, []string{task.ID}) {
				r.TaskIDs = append(r.TaskIDs, task.ID)
			}
		} else if err = s.draftApprovalDeferred(tx, *r, task.ID, "current task admission gate rejected draft"); err != nil {
			return err
		}
	}
	return nil
}
