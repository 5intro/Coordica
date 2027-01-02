package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// nodeConsoleActor checks the authenticated node again in the transaction so
// a stale Actor cannot read or write after its node has been revoked.
func nodeConsoleActor(tx *store.Tx, a Actor) (domain.Node, error) {
	var node domain.Node
	if a.Role != "node" || a.NodeID == "" || a.ID != a.NodeID {
		return node, domain.Fail("forbidden", "需要本机节点权限")
	}
	if err := tx.Get("node", a.NodeID, &node); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return node, domain.Fail("forbidden", "节点不存在")
		}
		return node, err
	}
	if node.Revoked {
		return node, domain.Fail("forbidden", "节点已撤销")
	}
	node.TokenHash = ""
	return node, nil
}

// NodeSnapshot exposes only this node's work and requirement proposals. It
// never derives its response from the owner snapshot or its audit event feed.
func (s *Service) NodeSnapshot(ctx context.Context, a Actor) (domain.NodeSnapshot, error) {
	result := domain.NodeSnapshot{APIVersion: domain.APIVersion, ClaimedPoolsScoped: true, NodeTestsSupported: true, Tasks: []domain.Task{}, Runs: []domain.Run{}, Requirements: []domain.Requirement{}}
	err := s.DB.View(ctx, func(tx *store.Tx) error {
		var err error
		if result.Node, err = nodeConsoleActor(tx, a); err != nil {
			return err
		}
		project, err := getProject(tx)
		if err == nil {
			result.ProjectName = project.Name
			result.ProjectPaused = project.Paused
			result.DeliveryMode = "center"
			if project.Publication != nil {
				switch project.Publication.DeliveryMode {
				case "node", "node_center_merge":
					result.DeliveryMode = project.Publication.DeliveryMode
				}
			}
		} else if !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		result.WorkspaceAccess = domain.NodeWorkspaceAccess(project.ID, result.Node.ID)
		if project.ID == "" {
			return nil
		}
		if result.RepositoryNetworkIssue, err = repositoryIssue(tx); err != nil {
			return err
		}
		readTests, manageTests, err := nodeOwnTestCapabilities(tx, result.Node.ID)
		if err != nil {
			return err
		}
		if readTests {
			result.WorkspaceAccess.Capabilities = append(result.WorkspaceAccess.Capabilities, domain.WorkspaceReadOwnTests)
		}
		if readTests && manageTests {
			result.WorkspaceAccess.Capabilities = append(result.WorkspaceAccess.Capabilities, domain.WorkspaceManageOwnTests)
		}
		runs, err := store.List[domain.Run](tx, "run")
		if err != nil {
			return err
		}
		ownRuns := make(map[string]domain.Run)
		latest := make(map[string]domain.Run)
		for _, run := range runs {
			if run.NodeID == a.NodeID {
				result.Runs = append(result.Runs, run)
				ownRuns[run.ID] = run
				prior, found := latest[run.TaskID]
				if !found || run.Generation > prior.Generation ||
					run.Generation == prior.Generation && run.StartedAt.After(prior.StartedAt) {
					latest[run.TaskID] = run
				}
			}
		}
		tasks, err := store.List[domain.Task](tx, "task")
		if err != nil {
			return err
		}
		claimedIDs := make(map[string]bool)
		for id := range latest {
			claimedIDs[id] = true
		}
		var shares []domain.WorkShare
		for _, task := range tasks {
			run, ownsHistory := latest[task.ID]
			if !ownsHistory {
				// A work-share binding before claim is not permission to read
				// the task. Only an authenticated committed Run grants scope.
				continue
			}
			assigned, err := assignedShareTask(tx, task, a.NodeID)
			if err != nil {
				return err
			}
			boundCurrent := domain.TaskClaimFenceMatches(task, run) && run.PolicyVersion == project.PolicyVersion
			if assigned && boundCurrent {
				// Only enrich a confirmed local assignment, never a former
				// assignee's history with another node's current diagnostics.
				if shares == nil {
					shares, err = store.List[domain.WorkShare](tx, "work_share")
					if err != nil {
						return err
					}
				}
				if err := sharePresentation(tx, &task, shares, s.Now()); err != nil {
					return err
				}
				result.AssignedTaskIDs = append(result.AssignedTaskIDs, task.ID)
			}
			current, ownsCurrent := ownRuns[task.CurrentRunID]
			if assigned && boundCurrent || ownsCurrent && domain.TaskClaimFenceMatches(task, current) && current.PolicyVersion == project.PolicyVersion {
				if task.DeliveryOutcome != nil && task.DeliveryOutcome.OriginalNodeID == a.NodeID {
					if err := deliveryOutcomePresentation(tx, project, &task, s.Now()); err != nil {
						return err
					}
				} else {
					task.DeliveryOutcome = nil
				}
				result.Tasks = append(result.Tasks, domain.ScopedClaimedNodeTask(task, run, a.NodeID, claimedIDs))
			} else {
				// A prior execution receipt is not authorization to inspect a
				// later version of the transferred task or its new assignee.
				result.HistoricalTaskIDs = append(result.HistoricalTaskIDs, task.ID)
				result.Tasks = append(result.Tasks, domain.HistoricalNodeTask(run))
			}
		}
		requirements, err := store.List[domain.Requirement](tx, "requirement")
		if err != nil {
			return err
		}
		ownRequirements := make(map[string]bool)
		for _, requirement := range requirements {
			if requirement.SourceNodeID == a.NodeID {
				ownRequirements[requirement.ID] = true
			}
		}
		for _, requirement := range requirements {
			if ownRequirements[requirement.ID] {
				var related []string
				for _, id := range requirement.RelatedIDs {
					if ownRequirements[id] {
						related = append(related, id)
					}
				}
				requirement.RelatedIDs = related
				if _, claimed := latest[requirement.RelatedTaskID]; !claimed {
					requirement.RelatedTaskID = ""
				}
				result.Requirements = append(result.Requirements, requirement)
			}
		}
		if project.ID != "" {
			result.Workbench, err = runnerReceipts(tx, project.ID, result)
			if err != nil {
				return err
			}
			settings, err := automation(tx)
			if err != nil {
				return err
			}
			visible := map[string]bool{}
			for _, id := range result.AssignedTaskIDs {
				visible[id] = true
			}
			for _, task := range result.Tasks {
				for _, run := range result.Runs {
					if task.CurrentRunID == run.ID && domain.TaskClaimFenceMatches(task, run) && run.PolicyVersion == project.PolicyVersion {
						visible[task.ID] = true
					}
				}
			}
			d, err := dispatchDiagnostics(tx, s, project, settings, []domain.Node{result.Node}, tasks, runs, visible, true)
			if err == nil && len(d.Nodes) == 1 {
				result.DispatchDiagnostics = &domain.RunnerDispatchDiagnostics{Status: d.Nodes[0], TaskAssessments: d.Tasks}
			}
			return err
		}
		return nil
	})
	if err != nil {
		return domain.NodeSnapshot{}, err
	}
	return result, nil
}

// SubmitRequirement records a proposal for owner consideration. It does not
// create a task, grant an execution lease, or approve any work.
func (s *Service) SubmitRequirement(ctx context.Context, a Actor, key string, proposal domain.RequirementProposal) (json.RawMessage, error) {
	if a.Role != "node" || a.NodeID == "" || a.ID != a.NodeID {
		return nil, domain.Fail("forbidden", "需要本机节点权限")
	}
	proposal.Title = strings.TrimSpace(proposal.Title)
	proposal.Body = strings.TrimSpace(proposal.Body)
	if err := domain.ValidateRequirementProposal(proposal); err != nil {
		return nil, err
	}
	return s.mutateWithCheck(ctx, a, key, "requirement.submit", proposal, func(tx *store.Tx) error {
		_, err := nodeConsoleActor(tx, a)
		return err
	}, func(tx *store.Tx) (any, error) {
		if proposal.RelatedTaskID != "" {
			runs, err := store.List[domain.Run](tx, "run")
			if err != nil {
				return nil, err
			}
			authorized := false
			for _, run := range runs {
				if run.NodeID == a.NodeID && run.TaskID == proposal.RelatedTaskID {
					authorized = true
					break
				}
			}
			var task domain.Task
			if err := tx.Get("task", proposal.RelatedTaskID, &task); err != nil {
				if errors.Is(err, domain.ErrNotFound) {
					return nil, domain.Fail("forbidden", "只能关联本机任务")
				}
				return nil, err
			}
			if !authorized {
				return nil, domain.Fail("forbidden", "只能关联本机任务")
			}
		}
		return s.createRequirement(tx, a, domain.Requirement{Title: proposal.Title, Body: proposal.Body, SourceNodeID: a.NodeID, RelatedTaskID: proposal.RelatedTaskID})
	})
}
