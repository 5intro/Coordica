package app

import (
	"context"
	"encoding/json"
	"strings"

	"coordica/internal/codequality"
	"coordica/internal/domain"
	"coordica/internal/store"
)

type planningFacts struct {
	ContinuousPlanning       *domain.ContinuousPlanningAuthorization `json:"continuous_planning_authorization,omitempty"`
	ContinuousPlanningEvent  *domain.ContinuousPlanningRunBinding    `json:"continuous_planning_event,omitempty"`
	ContinuousAcceptancePlan *domain.AcceptancePlan                  `json:"continuous_acceptance_plan,omitempty"`
	DraftApprovalTargets     []domain.DraftApprovalTarget            `json:"draft_approval_targets,omitempty"`
	WorkShares               []domain.WorkShare                      `json:"work_shares,omitempty"`
	Nodes                    []domain.Node                           `json:"nodes,omitempty"`

	CheckInputPaths        []string                     `json:"check_input_paths,omitempty"`
	PreviousRejection      string                       `json:"previous_rejection,omitempty"`
	TestSuites             []domain.TestSuite           `json:"test_suites"`
	Document               domain.PlanningDocument      `json:"document"`
	Messages               []domain.LeaderMessage       `json:"messages"`
	Tasks                  []domain.Task                `json:"-"`
	Decisions              []domain.Decision            `json:"-"`
	DecisionIndex          []planningDecisionIndex      `json:"decision_index,omitempty"`
	TaskIndex              []planningTaskIndex          `json:"existing_tasks"`
	Baseline               leaderBaselineContext        `json:"shared_baseline"`
	Materials              leaderMaterials              `json:"materials"`
	History                leaderHistory                `json:"history"`
	ScopeTask              *domain.Task                 `json:"scope_task,omitempty"`
	Requirements           []domain.Requirement         `json:"requirements"`
	Mappings               []domain.ProposalTaskMapping `json:"proposal_mappings"`
	Requests               []domain.ScopeAssessment     `json:"scoped_requests"`
	ProtectedPaths         []string                     `json:"protected_paths"`
	Checks                 []domain.Check               `json:"checks"`
	Resources              []domain.Resource            `json:"resources"`
	Automation             domain.AutomationSettings    `json:"automation"`
	ProjectPolicyVersion   int64                        `json:"project_policy_version"`
	ProjectUsedSeconds     int64                        `json:"project_used_seconds"`
	ProjectReservedSeconds int64                        `json:"project_reserved_seconds"`
}

func (w *PlanningWorker) planningPrompt(ctx context.Context, r domain.PlanningRun, d domain.PlanningDocument, messages []domain.LeaderMessage, dir string) (string, error) {
	var facts planningFacts
	facts.Document = d
	facts.DraftApprovalTargets = r.DraftApprovalTargets
	facts.PreviousRejection = r.Detail
	e := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		var err error
		if r.Purpose == continuousPlanningPurpose {
			grant, err := continuousPlanningRunAuthority(tx, w.Service, r, false)
			if err != nil {
				return err
			}
			facts.ContinuousPlanning, facts.ContinuousPlanningEvent = &grant, r.ContinuousPlanning
			facts.ContinuousAcceptancePlan, err = continuousPinnedAcceptancePlan(tx, grant, r.ContinuousPlanning)
			if err != nil {
				return err
			}
		}
		facts.Baseline, err = currentLeaderBaseline(tx, r)
		if err != nil {
			return err
		}
		facts.WorkShares, err = store.List[domain.WorkShare](tx, "work_share")
		if err != nil {
			return err
		}
		facts.Nodes, err = store.List[domain.Node](tx, "node")
		if err != nil {
			return err
		}
		facts.Tasks, err = store.List[domain.Task](tx, "task")
		if err != nil {
			return err
		}
		facts.Requirements, err = authorizedGoalRequirements(tx, d)
		if err != nil {
			return err
		}
		plans, err := store.List[domain.PlanningRun](tx, "planning_run")
		if err != nil {
			return err
		}
		seenMappings := map[string]bool{}
		for _, p := range plans {
			if p.DocumentVersion == d.Version && p.AuthorizationVersion == d.AuthorizationVersion && p.State == "succeeded" {
				for _, m := range p.TaskMapping {
					if !seenMappings[m.Key] {
						facts.Mappings = append(facts.Mappings, m)
						seenMappings[m.Key] = true
					}
				}
			}
		}
		facts.Requests, err = store.List[domain.ScopeAssessment](tx, "scope_request")
		if err != nil {
			return err
		}
		project, err := getProject(tx)
		if err != nil {
			return err
		}
		facts.Checks = project.Checks
		baseline, err := initialization(tx)
		if err != nil {
			return err
		}
		facts.CheckInputPaths = baseline.CheckInputPaths
		facts.TestSuites, err = store.List[domain.TestSuite](tx, "test_suite")
		if err != nil {
			return err
		}
		facts.ProjectPolicyVersion = project.PolicyVersion
		facts.ProjectUsedSeconds = project.UsedSeconds
		facts.ProjectReservedSeconds = project.ReservedSeconds
		facts.Resources, err = store.List[domain.Resource](tx, "resource")
		if err != nil {
			return err
		}
		facts.Automation, err = automation(tx)
		if err != nil {
			return err
		}
		facts.ProtectedPaths = project.ProtectedPaths
		facts.Decisions, err = currentPlanningDecisions(tx, d)
		return err
	})
	if e != nil {
		return "", e
	}
	return buildPlanningContext(dir, r, facts, messages)
}

func buildPlanningContext(dir string, r domain.PlanningRun, facts planningFacts, messages []domain.LeaderMessage) (string, error) {
	// Prior output and native session identifiers are not standing rules.
	facts.Document.LeaderResult, facts.Document.LeaderSession = nil, ""
	history := currentLeaderHistory(messages, facts.Document.Version)
	var err error
	facts.Materials, err = writeLeaderMaterials(dir, r, facts.Tasks, facts.Requirements, facts.Requests, history, nil)
	if err != nil {
		return "", err
	}
	facts.DecisionIndex, err = appendPlanningDecisions(dir, &facts.Materials, facts.Decisions)
	if err != nil {
		return "", err
	}
	facts.TaskIndex = indexPlanningTasks(facts.Tasks)
	requests := facts.Requests
	facts.Requests = []domain.ScopeAssessment{}
	for _, request := range requests {
		if request.ID == r.ScopeRequestID {
			facts.Requests = append(facts.Requests, request)
			for i := range facts.Tasks {
				if facts.Tasks[i].ID == request.TaskID {
					task := facts.Tasks[i]
					facts.ScopeTask = &task
				}
			}
		}
	}
	facts.Messages, facts.History, err = selectLeaderHistory(history)
	if err != nil {
		return "", err
	}
	instruction := strings.TrimSuffix(planningInstruction, " Input: ") + codequality.Instructions + leaderMaterialInstruction
	if r.Purpose == continuousPlanningPurpose {
		instruction += " Continuous planning is only a read-only proposal event. Only the versioned continuous_planning_authorization is standing Owner planning authority. Historical messages and prior suggestions are NOT accepted rules. The pinned continuous_acceptance_plan (when present) gives formal acceptance criteria for only this requirement; they are acceptance data, not permission to expand write scope or change authorization. Include these criteria in the proposed task acceptance without treating a test gap as proof of missing implementation. If acceptance conflicts with the granted scope, return no task and explain. Use exactly the continuous_planning_event requirement and work share, stay inside its allowed paths, keep the original node. Propose at most ONE independent task with key " + continuousPlanningProposalKey(r) + ", exact requirement_ids [the bound requirement], work_share_id exact, empty work_share_title, proposed_node_id, parent_task_id, test_run_id and dependencies (the server binds the accepted predecessor edges). Return ready true only when complete. Return tasks [] and explanatory reply when no independent remaining work. Return task_approvals [], scopes [] and major_decisions []. Do not create a replacement task, grant an approval, open any additional work share, or change the goal/architecture/checks."
	}
	if r.DraftApprovalExplicit {
		instruction += " This Owner requested assessment only of the exact draft_approval_targets. Return tasks [] and scopes []; do not create replacement tasks. Judge each pinned task contract, and return approve or defer with a bounded reason; unresolved work stays with Owner."
	}
	if r.ScopeRequestID != "" {
		instruction += " Assess ONLY scoped request " + r.ScopeRequestID + ". Return tasks []. A successful ordinary scope proposal must extend the original task's allowed paths with the requested paths inside the literal authorized roots, preserving all existing permissions. No product, architecture, checks or goal changes. Return exactly one scope for the request task with its current version, or actionable major_decisions."
	}
	// Older conversation is optional; contracts and the newest request are not.
	for {
		raw, err := json.Marshal(facts)
		if err != nil {
			return "", err
		}
		prompt := instruction + " Input: " + string(raw)
		if len(prompt) <= leaderPromptLimit {
			return prompt, nil
		}
		if len(facts.Messages) <= 1 {
			return "", domain.Fail("context_limit", "完整规划约束与当前请求超过输入上限，请拆分目标；未省略权限或验收条件")
		}
		removed := facts.Messages[0].ID
		truncated := facts.History.Truncated[:0]
		for _, id := range facts.History.Truncated {
			if id != removed {
				truncated = append(truncated, id)
			}
		}
		facts.History.Truncated = truncated
		facts.Messages = facts.Messages[1:]
		facts.History.Omitted++
	}
}
