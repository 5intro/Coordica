package domain

import "time"

// Goal authorization is independent of the mandatory shared project baseline.
type AutomationSettings struct {
	AutoApproveTasks       bool   `json:"auto_approve_tasks"`
	EnforceTimeLimits      bool   `json:"enforce_time_limits,omitempty"`
	ProgressCheckSeconds   int64  `json:"progress_check_seconds,omitempty"`
	Version                int64  `json:"version"`
	Enabled                bool   `json:"enabled"`
	DevelopmentTool        string `json:"development_tool"`
	DevelopmentModel       string `json:"development_model"`
	LeaderTool             string `json:"leader_tool"`
	LeaderModel            string `json:"leader_model"`
	LeaderReasoningEffort  string `json:"leader_reasoning_effort,omitempty"`
	PlanningTimeoutSeconds int64  `json:"planning_timeout_seconds"`
	PlanningBudgetSeconds  int64  `json:"planning_budget_seconds"`
	PlanningMaxRetries     int    `json:"planning_max_retries"`
}

func DefaultAutomationSettings() AutomationSettings {
	return AutomationSettings{Version: 1, ProgressCheckSeconds: DefaultProgressCheckSeconds, DevelopmentTool: "codex", DevelopmentModel: "gpt-6.1-sol", LeaderTool: "codex", LeaderModel: "gpt-6.1-sol", PlanningTimeoutSeconds: 300, PlanningMaxRetries: 2}
}

type TaskApprovalAutomationRequest struct {
	ExpectedVersion int64 `json:"expected_version"`
	Enabled         *bool `json:"enabled"`
}

// LeaderTaskApproval records who and which stopped execution approved the
// exact task contract. It is an audit receipt, not a source of authority.
type LeaderTaskApproval struct {
	EvaluatedDraft           bool      `json:"evaluated_draft,omitempty"`
	PolicyVersion            int64     `json:"policy_version"`
	TestPolicyVersion        int64     `json:"test_policy_version"`
	PolicyDigest             string    `json:"policy_digest"`
	PlanningRunID            string    `json:"planning_run_id"`
	PlanningGeneration       int64     `json:"planning_generation"`
	AutomationVersion        int64     `json:"automation_version"`
	TaskVersion              int64     `json:"task_version"`
	AuthorizationVersion     int64     `json:"authorization_version"`
	BaselineVersion          int64     `json:"baseline_version"`
	BaselineDigest           string    `json:"baseline_digest"`
	GoalVersion              int64     `json:"goal_version"`
	GoalAuthorizationVersion int64     `json:"goal_authorization_version"`
	Reason                   string    `json:"reason"`
	ApprovedAt               time.Time `json:"approved_at"`
}

type AutomationRequest struct {
	ExpectedVersion int64              `json:"expected_version"`
	Settings        AutomationSettings `json:"settings"`
}
type PlanningDocument struct {
	LeaderRunID                  string        `json:"leader_run_id,omitempty"`
	ApprovedAuthorizationVersion int64         `json:"approved_authorization_version"`
	Version                      int64         `json:"version"`
	AuthorizationVersion         int64         `json:"authorization_version"`
	ApprovedVersion              int64         `json:"approved_version"`
	Objective                    string        `json:"objective"`
	NonGoals                     string        `json:"non_goals"`
	Acceptance                   string        `json:"acceptance"`
	RequirementIDs               []string      `json:"requirement_ids"`
	Architecture                 string        `json:"architecture"`
	DirectoryOutline             string        `json:"directory_outline"`
	AllowedRoots                 []string      `json:"allowed_roots"`
	BudgetSeconds                int64         `json:"budget_seconds"`
	UsedSeconds                  int64         `json:"used_seconds"`
	ReservedSeconds              int64         `json:"reserved_seconds"`
	PlanningUsedSeconds          int64         `json:"planning_used_seconds"`
	PlanningReservedSeconds      int64         `json:"planning_reserved_seconds"`
	Status                       string        `json:"status"`
	AdmittedDocumentVersion      int64         `json:"admitted_document_version"`
	AdmittedAuthorizationVersion int64         `json:"admitted_authorization_version"`
	MissingItems                 []string      `json:"missing_items"`
	LeaderResult                 *LeaderResult `json:"leader_result,omitempty"`
	LeaderSession                string        `json:"leader_session"`
}
type PlanningSaveRequest struct {
	ExpectedVersion int64            `json:"expected_version"`
	Document        PlanningDocument `json:"document"`
}
type LeaderMessage struct {
	ID              string    `json:"id"`
	DocumentVersion int64     `json:"document_version"`
	Role            string    `json:"role"`
	Text            string    `json:"text"`
	CreatedAt       time.Time `json:"created_at"`
}
type PlanningAnswerReceipt struct {
	ReplyToRunID string        `json:"reply_to_run_id"`
	Run          PlanningRun   `json:"run"`
	Message      LeaderMessage `json:"message"`
}

// DraftApprovalRequestTarget is an optional explicit Owner evaluation
// selection; it is not an approval or task mutation.
type DraftApprovalRequestTarget struct {
	TaskID                       string `json:"task_id"`
	ExpectedVersion              int64  `json:"expected_version"`
	ExpectedAuthorizationVersion int64  `json:"expected_authorization_version"`
}
type DraftApprovalTarget struct {
	TaskID               string `json:"task_id"`
	TaskVersion          int64  `json:"task_version"`
	AuthorizationVersion int64  `json:"authorization_version"`
	ContractDigest       string `json:"contract_digest"`
}
type DraftTaskApprovalProposal struct {
	TaskID                       string `json:"task_id"`
	ExpectedVersion              int64  `json:"expected_version"`
	ExpectedAuthorizationVersion int64  `json:"expected_authorization_version"`
	ContractDigest               string `json:"contract_digest"`
	Decision                     string `json:"decision"`
	Reason                       string `json:"reason"`
}
type PlanningMessageRequest struct {
	DraftApprovalTargets []DraftApprovalRequestTarget `json:"draft_approval_targets,omitempty"`
	ReplyToRunID         string                       `json:"reply_to_run_id,omitempty"`
	Question             string                       `json:"question,omitempty"`
	ExpectedVersion      int64                        `json:"expected_version"`
	Text                 string                       `json:"text"`
}
type TaskProposal struct {
	WorkShareID    string `json:"work_share_id,omitempty"`
	WorkShareTitle string `json:"work_share_title,omitempty"`
	ProposedNodeID string `json:"proposed_node_id,omitempty"`
	ParentTaskID   string `json:"parent_task_id,omitempty"`

	TestRunID      string   `json:"test_run_id,omitempty"`
	Key            string   `json:"key"`
	Title          string   `json:"title"`
	Objective      string   `json:"objective"`
	Acceptance     string   `json:"acceptance"`
	RequirementIDs []string `json:"requirement_ids"`
	Paths          []string `json:"paths"`
	Dependencies   []string `json:"dependencies"`
	HotResources   []string `json:"hot_resources"`
	BudgetSeconds  int64    `json:"budget_seconds"`
	MaxRunSeconds  int64    `json:"max_run_seconds"`
	MaxRepairs     int      `json:"max_repairs"`
	MaxRetries     int      `json:"max_retries"`
}
type ScopeProposal struct {
	TaskID          string   `json:"task_id"`
	ExpectedVersion int64    `json:"expected_version"`
	Paths           []string `json:"paths"`
	Reason          string   `json:"reason"`
}
type DecisionOption struct {
	Action string `json:"action"`
	Label  string `json:"label"`
	Impact string `json:"impact"`
}
type DecisionBrief struct {
	Question       string           `json:"question"`
	Why            string           `json:"why"`
	Options        []DecisionOption `json:"options"`
	Recommendation string           `json:"recommendation"`
	Rationale      string           `json:"rationale"`
	RelatedTaskIDs []string         `json:"related_task_ids"`
}
type MajorDecisionProposal struct {
	Brief    *DecisionBrief `json:"brief,omitempty"`
	Kind     string         `json:"kind"`
	Evidence string         `json:"evidence"`
	Actions  []string       `json:"actions"`
}
type LeaderResult struct {
	TaskApprovals  []DraftTaskApprovalProposal `json:"task_approvals,omitempty"`
	Reply          string                      `json:"reply"`
	Ready          bool                        `json:"ready"`
	MissingItems   []string                    `json:"missing_items"`
	Clarifications []string                    `json:"clarifications"`
	Tasks          []TaskProposal              `json:"tasks"`
	Scopes         []ScopeProposal             `json:"scopes"`
	MajorDecisions []MajorDecisionProposal     `json:"major_decisions"`
}
type ProposalTaskMapping struct {
	Key    string `json:"key"`
	TaskID string `json:"task_id"`
}
type PlanningRun struct {
	ContinuousPlanning    *ContinuousPlanningRunBinding `json:"continuous_planning,omitempty"`
	DraftApprovalExplicit bool                          `json:"draft_approval_explicit,omitempty"`
	DraftApprovalTargets  []DraftApprovalTarget         `json:"draft_approval_targets,omitempty"`
	ApprovalPolicyDigest  string                        `json:"approval_policy_digest,omitempty"`
	DocumentBinding       *DocumentBinding              `json:"document_binding,omitempty"`
	FailureAssessmentID   string                        `json:"failure_assessment_id,omitempty"`
	FailureResult         *FailureRecoveryPlan          `json:"failure_result,omitempty"`
	Leader                *LeaderSelection              `json:"leader,omitempty"`
	RequirementChangeID   string                        `json:"requirement_change_id,omitempty"`
	RequirementRevisions  map[string]int64              `json:"requirement_revisions,omitempty"`
	RequirementResult     *RequirementPlan              `json:"requirement_result,omitempty"`
	BaselineVersion       int64                         `json:"baseline_version"`
	BaselineDigest        string                        `json:"baseline_digest"`
	Purpose               string                        `json:"purpose,omitempty"` // empty legacy purpose means evaluation
	ConversationID        string                        `json:"conversation_id,omitempty"`
	AccountingTarget      string                        `json:"accounting_target,omitempty"`
	ScopeRequestID        string                        `json:"scope_request_id"`
	ExecutionAdapter      string                        `json:"execution_adapter"`
	ProcessID             int                           `json:"process_id"`
	WorkingDirectory      string                        `json:"working_directory"`
	TaskMapping           []ProposalTaskMapping         `json:"task_mapping"`
	ID                    string                        `json:"id"`
	Version               int64                         `json:"version"`
	DocumentVersion       int64                         `json:"document_version"`
	AuthorizationVersion  int64                         `json:"authorization_version"`
	AutomationVersion     int64                         `json:"automation_version"`
	Generation            int64                         `json:"generation"`
	State                 string                        `json:"state"`
	Attempt               int                           `json:"attempt"`
	MaxRetries            int                           `json:"max_retries"`
	GrantSeconds          int64                         `json:"grant_seconds"`
	ElapsedSeconds        int64                         `json:"elapsed_seconds"`
	LeaseUntil            time.Time                     `json:"lease_until"`
	Deadline              time.Time                     `json:"deadline"`
	StartedAt             time.Time                     `json:"started_at"`
	TreeStopped           bool                          `json:"tree_stopped"`
	Settled               bool                          `json:"settled"`
	SessionID             string                        `json:"session_id"`
	Detail                string                        `json:"detail"`
	PendingResult         *LeaderResult                 `json:"pending_result,omitempty"`
	TaskIDs               []string                      `json:"task_ids"`
}
type Decision struct {
	Brief                *DecisionBrief `json:"brief,omitempty"`
	ID                   string         `json:"id"`
	Version              int64          `json:"version"`
	SourceKind           string         `json:"source_kind"`
	SourceID             string         `json:"source_id"`
	SourceVersion        int64          `json:"source_version"`
	DocumentVersion      int64          `json:"document_version"`
	AuthorizationVersion int64          `json:"authorization_version"`
	Kind                 string         `json:"kind"`
	Evidence             string         `json:"evidence"`
	Actions              []string       `json:"actions"`
	Status               string         `json:"status"`
	Resolution           string         `json:"resolution"`
}
type DecisionResolveRequest struct {
	ExpectedVersion       int64  `json:"expected_version"`
	ExpectedSourceVersion int64  `json:"expected_source_version"`
	Action                string `json:"action"`
	Evidence              string `json:"evidence"`
}
type ToolScheduling struct {
	Tool            string `json:"tool"`
	Enabled         bool   `json:"enabled"`
	Implement       bool   `json:"implement"`
	Review          bool   `json:"review"`
	Model           string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}
type NodeConfigureRequest struct {
	SaveUnverifiedPreferences bool             `json:"save_unverified_preferences,omitempty"`
	ExpectedVersion           int64            `json:"expected_version"`
	Name                      string           `json:"name"`
	Capacity                  int              `json:"capacity"`
	Draining                  bool             `json:"draining"`
	DisabledNewWork           bool             `json:"disabled_new_work"`
	Tools                     []ToolScheduling `json:"tools"`
}
type BlockItem struct {
	Kind     string   `json:"kind"`
	ObjectID string   `json:"object_id"`
	Reason   string   `json:"reason"`
	Actions  []string `json:"actions"`
}

// GoalContext is the authorized context needed by an assigned execution. It
// excludes Leader conversations, decisions, planning runs and owner authority.
type GoalContext struct {
	Version              int64    `json:"version"`
	AuthorizationVersion int64    `json:"authorization_version"`
	Objective            string   `json:"objective"`
	NonGoals             string   `json:"non_goals"`
	Acceptance           string   `json:"acceptance"`
	Architecture         string   `json:"architecture"`
	DirectoryOutline     string   `json:"directory_outline"`
	AllowedRoots         []string `json:"allowed_roots"`
}

// RunScopeRequest is bound to the authenticated Run transport, never an owner grant.
type RunScopeRequest struct {
	Preservation *ScopePreservationReceipt `json:"preservation,omitempty"`

	Generation int64    `json:"generation"`
	Reason     string   `json:"reason"`
	Paths      []string `json:"paths"`
}
type ScopeAssessment struct {
	PreservationRequired bool                      `json:"preservation_required,omitempty"`
	Preservation         *ScopePreservationReceipt `json:"preservation,omitempty"`

	NodeID        string   `json:"node_id,omitempty"`
	ProposedPaths []string `json:"proposed_paths,omitempty"`
	Resolution    string   `json:"resolution,omitempty"`

	ID                       string   `json:"id"`
	Version                  int64    `json:"version"`
	RunID                    string   `json:"run_id"`
	Generation               int64    `json:"generation"`
	TaskID                   string   `json:"task_id"`
	TaskVersion              int64    `json:"task_version"`
	AuthorizationVersion     int64    `json:"authorization_version"`
	GoalVersion              int64    `json:"goal_version"`
	GoalAuthorizationVersion int64    `json:"goal_authorization_version"`
	AutomationVersion        int64    `json:"automation_version"`
	PolicyVersion            int64    `json:"policy_version"`
	Reason                   string   `json:"reason"`
	Paths                    []string `json:"paths"`
	State                    string   `json:"state"`
}

// ScopeResolutionRequest names one proposed scope and current task version.
type ScopeResolutionRequest struct {
	ExpectedVersion     int64  `json:"expected_version"`
	ExpectedTaskVersion int64  `json:"expected_task_version"`
	Action              string `json:"action"`
	Reason              string `json:"reason"`
}

// A group records one advisory choice against every independently fenced
// planning source. It never performs task/project/candidate authorization.
type DecisionGroupMember struct {
	ID                    string `json:"id"`
	ExpectedVersion       int64  `json:"expected_version"`
	ExpectedSourceVersion int64  `json:"expected_source_version"`
}
type DecisionGroupResolveRequest struct {
	Members  []DecisionGroupMember `json:"members"`
	Action   string                `json:"action"`
	Evidence string                `json:"evidence"`
}
