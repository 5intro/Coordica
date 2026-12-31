package domain

// WorkspaceAccess describes the authenticated console's server-confirmed role
// and operation families. It is display metadata, not a transferable grant:
// every API operation still checks its actor and exact resource scope.
type WorkspaceAccess struct {
	Role         string   `json:"role"`
	ProjectID    string   `json:"project_id,omitempty"`
	NodeID       string   `json:"node_id,omitempty"`
	Capabilities []string `json:"capabilities"`
}

const (
	WorkspaceReadAssignedTasks   = "read_assigned_tasks"
	WorkspaceReadOwnRuns         = "read_own_runs"
	WorkspaceReadOwnRequirements = "read_own_requirements"
	WorkspaceReadOwnReceipts     = "read_own_receipts"
	WorkspaceReadSharedDocuments = "read_shared_documents"
	WorkspaceReadOwnCapabilities = "read_own_capabilities"
	WorkspaceSubmitRequirement   = "submit_requirement"
	WorkspaceReadOwnTests        = "read_own_tests"
	WorkspaceManageOwnTests      = "manage_own_tests"
)

func OwnerWorkspaceAccess(projectID string) *WorkspaceAccess {
	return &WorkspaceAccess{Role: "owner", ProjectID: projectID, Capabilities: []string{
		"read_project", "manage_requirements", "manage_tasks", "manage_reviews", "manage_blocks",
		"manage_nodes", "manage_documents", "manage_tests", "manage_settings", "manage_leader", "pair_nodes",
	}}
}

func NodeWorkspaceAccess(projectID, nodeID string) *WorkspaceAccess {
	capabilities := []string{
		WorkspaceReadAssignedTasks, WorkspaceReadOwnRuns, WorkspaceReadOwnRequirements,
		WorkspaceReadOwnReceipts, WorkspaceReadSharedDocuments, WorkspaceReadOwnCapabilities,
	}
	if projectID != "" {
		capabilities = append(capabilities, WorkspaceSubmitRequirement)
	}
	return &WorkspaceAccess{Role: "node", ProjectID: projectID, NodeID: nodeID, Capabilities: capabilities}
}

// ValidNodeWorkspaceAccess is also used by the local Runner proxy. An older
// Center may omit the optional contract; it never implies Owner authority.
func ValidNodeWorkspaceAccess(access *WorkspaceAccess, nodeID string) bool {
	if access == nil {
		return true
	}
	if nodeID == "" || access.Role != "node" || access.NodeID != nodeID || access.Capabilities == nil {
		return false
	}
	allowed := map[string]bool{}
	for _, c := range NodeWorkspaceAccess(access.ProjectID, nodeID).Capabilities {
		allowed[c] = true
	}
	if access.ProjectID != "" {
		allowed[WorkspaceReadOwnTests] = true
		allowed[WorkspaceManageOwnTests] = true
	}
	var readTests, manageTests bool
	for _, c := range access.Capabilities {
		if !allowed[c] {
			return false
		}
		delete(allowed, c)
		if c == WorkspaceReadOwnTests {
			readTests = true
		}
		if c == WorkspaceManageOwnTests {
			manageTests = true
		}
	}
	return !manageTests || readTests
}

// HistoricalNodeTask projects only an authenticated own Run when no immutable
// old Task body is available. Current versions and new assignees stay private.
func HistoricalNodeTask(run Run) Task {
	return Task{ID: run.TaskID, Title: "历史执行关联任务", Tool: run.Tool,
		State: run.State, Generation: run.Generation, CurrentRunID: run.ID, CreatedAt: run.StartedAt}
}

// Exact task/run fence; a previously owned task ID alone never grants a
// newer contract revision or re-routed generation.
func TaskClaimFenceMatches(task Task, run Run) bool {
	return run.ID != "" && run.Generation > 0 && run.TaskID == task.ID && run.Generation == task.Generation &&
		run.AuthorizationVersion == task.AuthorizationVersion && run.BaselineVersion == task.BaselineVersion &&
		run.BaselineDigest == task.BaselineDigest && run.GoalVersion == task.GoalVersion &&
		run.GoalAuthorizationVersion == task.GoalAuthorizationVersion
}

// ScopedClaimedNodeTask retains the current fixed work contract only when
// the caller already verified this exact Run/Task fence. No related task or
// node identifier is exported unless that node is the authenticated self
// or the linked task was also actually claimed here.
func ScopedClaimedNodeTask(task Task, run Run, nodeID string, claimed map[string]bool) Task {
	// Leader approval evidence is an Owner audit record, not node task content.
	task.LeaderApproval = nil
	if task.DevelopmentNodeID != nodeID {
		task.DevelopmentNodeID = ""
	}
	if task.ReviewNodeID != nodeID {
		task.ReviewNodeID = ""
	}
	if task.MergeNodeID != nodeID && task.MergeNodeID != "center" {
		task.MergeNodeID = ""
	}
	if task.AssignedNodeID != nodeID {
		task.AssignedNodeID = ""
	}
	if task.CodexPilotNodeID != nodeID {
		task.CodexPilotNodeID = ""
	}
	if !claimed[task.ParentTaskID] {
		task.ParentTaskID = ""
	}
	if !claimed[task.FailureSourceTaskID] {
		task.FailureSourceTaskID = ""
	}
	task.RequirementChangeID, task.FailureAssessmentID, task.FailureRecheckID, task.TestRunID = "", "", "", ""
	var dependencies []string
	for _, id := range task.Dependencies {
		if claimed[id] {
			dependencies = append(dependencies, id)
		}
	}
	task.Dependencies = dependencies
	var requirementIDs []string
	revisions := map[string]int64{}
	for _, id := range task.RequirementIDs {
		if revision := run.RequirementRevisions[id]; revision > 0 {
			requirementIDs = append(requirementIDs, id)
			revisions[id] = revision
		}
	}
	task.RequirementIDs, task.RequirementRevisions = requirementIDs, revisions
	if task.CurrentRunID != run.ID {
		task.CurrentRunID = ""
	}
	return task
}
