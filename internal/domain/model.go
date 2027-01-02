// Package domain contains transport-neutral records and pure input rules.
// It has no dependency on a database, HTTP server, Git, or an agent SDK.
package domain

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const APIVersion = "v1"
const SourceVersion = "0.2.5-dev"

// Optional explicit time limits; cumulative spending is telemetry by default.
const MaxTaskBudgetSeconds int64 = 31536000 // 365 days, including manual extensions
const MaxRunDurationSeconds int64 = 604800  // 7 days; leases renew independently
// Initial task/Leader proposal limits are intentionally distinct from a
// versioned Owner budget amendment after quiescence and settlement.
const MaxTaskRepairs = 2
const MaxTaskRetries = 2
const MaxOwnerTaskRepairs = 100
const MaxOwnerTaskRetries = 100

type Check struct {
	Runtime        string   `json:"runtime,omitempty"`
	RequiredPaths  []string `json:"required_paths,omitempty"`
	OutputPaths    []string `json:"output_paths,omitempty"`
	Name           string   `json:"name"`
	Command        string   `json:"command"`
	Args           []string `json:"args"`
	TimeoutSeconds int64    `json:"timeout_seconds"`
}
type Project struct {
	Publication      *PublicationPolicy `json:"publication,omitempty"`
	ID               string             `json:"id"`
	Version          int64              `json:"version"`
	Name             string             `json:"name"`
	RepositoryURL    string             `json:"repository_url"`
	SourceRepository string             `json:"source_repository,omitempty"`
	TargetBranch     string             `json:"target_branch"`
	Paused           bool               `json:"paused"`
	// Deprecated: retained for wire/storage compatibility; ignored by all gates.
	TotalBudgetSeconds int64     `json:"total_budget_seconds"`
	UsedSeconds        int64     `json:"used_seconds"`
	ReservedSeconds    int64     `json:"reserved_seconds"`
	ProtectedPaths     []string  `json:"protected_paths"`
	Checks             []Check   `json:"checks"`
	PolicyVersion      int64     `json:"policy_version"`
	TestPolicyVersion  int64     `json:"test_policy_version,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
}
type Requirement struct {
	RelatedTaskID    string      `json:"related_task_id,omitempty"`
	ContentRevision  int64       `json:"content_revision,omitempty"`
	State            string      `json:"state,omitempty"`
	UpdatedAt        time.Time   `json:"updated_at,omitempty"`
	RelatedIDs       []string    `json:"related_ids,omitempty"`
	OriginalText     string      `json:"original_text,omitempty"`
	AssistantSummary string      `json:"assistant_summary,omitempty"`
	Source           *ChatSource `json:"source,omitempty"`
	ID               string      `json:"id"`
	Version          int64       `json:"version"`
	Title            string      `json:"title"`
	Body             string      `json:"body"`
	SourceNodeID     string      `json:"source_node_id,omitempty"`
	CreatedAt        time.Time   `json:"created_at"`
}
type RequirementProposal struct {
	RelatedTaskID string `json:"related_task_id,omitempty"`
	Title         string `json:"title"`
	Body          string `json:"body"`
}
type Task struct {
	ArtifactType      string                 `json:"artifact_type,omitempty"`
	DeliveryOutcome   *DeliveryOutcomeStatus `json:"delivery_outcome,omitempty"`
	LeaderApproval    *LeaderTaskApproval    `json:"leader_approval,omitempty"`
	ScopeContinuation *ScopeContinuation     `json:"scope_continuation,omitempty"`

	DevelopmentNodeID string `json:"development_node_id,omitempty"`
	ReviewNodeID      string `json:"review_node_id,omitempty"`
	MergeNodeID       string `json:"merge_node_id,omitempty"`

	WorkShareID              string            `json:"work_share_id,omitempty"`
	ParentTaskID             string            `json:"parent_task_id,omitempty"`
	AssignedNodeID           string            `json:"assigned_node_id,omitempty"`
	DispatchWaitReason       string            `json:"dispatch_wait_reason,omitempty"`
	CodexPilotNodeID         string            `json:"codex_pilot_node_id,omitempty"`
	FailureRecheckID         string            `json:"failure_recheck_id,omitempty"`
	FailureSourceTaskID      string            `json:"failure_source_task_id,omitempty"`
	FailureAssessmentID      string            `json:"failure_assessment_id,omitempty"`
	RequirementHoldReason    string            `json:"requirement_hold_reason,omitempty"`
	RequirementRevisions     map[string]int64  `json:"requirement_revisions,omitempty"`
	RequirementChangeID      string            `json:"requirement_change_id,omitempty"`
	TestRunID                string            `json:"test_run_id,omitempty"`
	Verification             *VerificationSpec `json:"verification,omitempty"`
	BaselineVersion          int64             `json:"baseline_version"`
	BaselineDigest           string            `json:"baseline_digest"`
	GoalVersion              int64             `json:"goal_version"`
	GoalAuthorizationVersion int64             `json:"goal_authorization_version"`
	ID                       string            `json:"id"`
	Version                  int64             `json:"version"`
	Title                    string            `json:"title"`
	Description              string            `json:"description"`
	Acceptance               string            `json:"acceptance"`
	RequirementIDs           []string          `json:"requirement_ids"`
	Dependencies             []string          `json:"dependencies"`
	AllowedPaths             []string          `json:"allowed_paths"`
	HotResources             []string          `json:"hot_resources"`
	Tool                     string            `json:"tool"`
	State                    string            `json:"state"`
	HoldReason               string            `json:"hold_reason"`
	ApprovedVersion          int64             `json:"approved_version"`
	AuthorizationVersion     int64             `json:"authorization_version"`
	Generation               int64             `json:"generation"`
	BudgetSeconds            int64             `json:"budget_seconds"`
	UsedSeconds              int64             `json:"used_seconds"`
	ReservedSeconds          int64             `json:"reserved_seconds"`
	MaxRunSeconds            int64             `json:"max_run_seconds"`
	MaxRepairs               int               `json:"max_repairs"`
	MaxRetries               int               `json:"max_retries"`
	Repairs                  int               `json:"repairs"`
	Retries                  int               `json:"retries"`
	CurrentRunID             string            `json:"current_run_id"`
	CurrentCandidateID       string            `json:"current_candidate_id"`
	CreatedAt                time.Time         `json:"created_at"`
}
type Capability struct {
	ExecutableSource       string        `json:"executable_source,omitempty"`
	DiscoveryCode          string        `json:"discovery_code,omitempty"`
	DSHFollowupExecution   bool          `json:"dsh_followup_execution,omitempty"`
	DSHFollowupPreparation bool          `json:"dsh_followup_preparation,omitempty"`
	DSHWorkbenchResume     bool          `json:"dsh_workbench_resume,omitempty"`
	Models                 []ModelOption `json:"models,omitempty"`
	ModelDiscovery         string        `json:"model_discovery,omitempty"`
	Tool                   string        `json:"tool"`
	Version                string        `json:"version"`
	// Installation presence is display metadata, never execution permission.
	Installed  bool   `json:"installed,omitempty"`
	Available  bool   `json:"available"`
	Structured bool   `json:"structured"`
	Protocol   string `json:"protocol,omitempty"`
	Review     bool   `json:"review"`
	ReadOnly   bool   `json:"read_only"`
	Resume     bool   `json:"resume"`
	Cancel     bool   `json:"cancel"`
	Detail     string `json:"detail"`
}
type Node struct {
	CodexDiagnostics          *NodeCodexDiagnostics       `json:"codex_diagnostics,omitempty"`
	FormalExecution           []NodeFormalEvidence        `json:"formal_execution,omitempty"`
	RuntimeIdentity           *NodeRuntimeIdentity        `json:"runtime_identity,omitempty"`
	FixedHandoffVersion       int                         `json:"fixed_handoff_version,omitempty"`
	LocalCenter               bool                        `json:"local_center,omitempty"`
	ExecutionPreflightVersion int                         `json:"execution_preflight_version,omitempty"`
	ExecutionPreflights       []ExecutionPreflightReceipt `json:"execution_preflights,omitempty"`

	NodeDeliveryRepository string           `json:"node_delivery_repository,omitempty"`
	NodeCenterMergeVersion int              `json:"node_center_merge_version,omitempty"`
	Draining               bool             `json:"draining"`
	DisabledNewWork        bool             `json:"disabled_new_work"`
	SchedulingConfigured   bool             `json:"scheduling_configured"`
	Tools                  []ToolScheduling `json:"tools"`
	ID                     string           `json:"id"`
	Version                int64            `json:"version"`
	Name                   string           `json:"name"`
	Platform               string           `json:"platform"`
	Capabilities           []Capability     `json:"capabilities"`
	Capacity               int              `json:"capacity"`
	Revoked                bool             `json:"revoked"`
	LastSeen               time.Time        `json:"last_seen"`
	TokenHash              string           `json:"-"`
}
type Run struct {
	DeliveryOutcomeVersion    int                        `json:"delivery_outcome_version,omitempty"`
	DeliveryOutcome           *DeliveryOutcomeReport     `json:"delivery_outcome,omitempty"`
	DeliveryBase              string                     `json:"delivery_base,omitempty"`
	DeliveryMain              string                     `json:"delivery_main,omitempty"`
	ReviewCommandObservations []ReviewCommandObservation `json:"review_command_observations,omitempty"`

	FixedHandoffDigest        string `json:"fixed_handoff_digest,omitempty"`
	ScopePreservationRequired bool   `json:"scope_preservation_required,omitempty"`

	ScopePreservation *ScopePreservationReceipt `json:"scope_preservation,omitempty"`

	FailureKind              string           `json:"failure_kind,omitempty"`
	CheckResults             []CheckResult    `json:"check_results,omitempty"`
	ReviewContractVersion    int              `json:"review_contract_version,omitempty"`
	ReviewRulesDigest        string           `json:"review_rules_digest,omitempty"`
	ProgressVersion          int              `json:"progress_version,omitempty"`
	ProgressCheckSeconds     int64            `json:"progress_check_seconds,omitempty"`
	Progress                 *RunProgress     `json:"progress,omitempty"`
	RequirementRevisions     map[string]int64 `json:"requirement_revisions,omitempty"`
	Model                    string           `json:"model,omitempty"`
	ReasoningEffort          string           `json:"reasoning_effort,omitempty"`
	CheckPlanDigest          string           `json:"check_plan_digest,omitempty"`
	TestReport               *TestReport      `json:"test_report,omitempty"`
	BaselineVersion          int64            `json:"baseline_version"`
	BaselineDigest           string           `json:"baseline_digest"`
	GoalVersion              int64            `json:"goal_version"`
	GoalAuthorizationVersion int64            `json:"goal_authorization_version"`
	ID                       string           `json:"id"`
	Version                  int64            `json:"version"`
	TaskID                   string           `json:"task_id"`
	NodeID                   string           `json:"node_id"`
	Kind                     string           `json:"kind"`
	Tool                     string           `json:"tool"`
	State                    string           `json:"state"`
	Generation               int64            `json:"generation"`
	AuthorizationVersion     int64            `json:"authorization_version"`
	PolicyVersion            int64            `json:"policy_version"`
	LeaseUntil               time.Time        `json:"lease_until"`
	Deadline                 time.Time        `json:"deadline"`
	GrantSeconds             int64            `json:"grant_seconds"`
	ElapsedSeconds           int64            `json:"elapsed_seconds"`
	Base                     string           `json:"base"`
	Head                     string           `json:"head"`
	CandidateID              string           `json:"candidate_id"`
	SessionID                string           `json:"session_id"`
	Detail                   string           `json:"detail"`
	Quiescent                bool             `json:"quiescent"`
	StartedAt                time.Time        `json:"started_at"`
	FinishedAt               *time.Time       `json:"finished_at,omitempty"`
}
type Review struct {
	RulesDigest string             `json:"rules_digest,omitempty"`
	Issues      []ReviewFinding    `json:"issues,omitempty"`
	Resolutions []ReviewResolution `json:"resolutions,omitempty"`
	Recovery    *RecoveryHint      `json:"recovery,omitempty"`
	Candidate   string             `json:"candidate"`
	Verdict     string             `json:"verdict"`
	Summary     string             `json:"summary"`
	Findings    []string           `json:"findings"`
	RunID       string             `json:"run_id"`
}
type CheckDiagnostic struct {
	Stage            string   `json:"stage"`
	Runtime          string   `json:"runtime,omitempty"`
	RuntimeVersion   string   `json:"runtime_version,omitempty"`
	WorkingDirectory string   `json:"working_directory"`
	RequiredPaths    []string `json:"required_paths,omitempty"`
	AssertionState   string   `json:"assertion_state"`
	FailureKind      string   `json:"failure_kind,omitempty"`
}
type CheckResult struct {
	Diagnostic      *CheckDiagnostic `json:"diagnostic,omitempty"`
	Name            string           `json:"name"`
	Passed          bool             `json:"passed"`
	ExitCode        int              `json:"exit_code"`
	Output          string           `json:"output"`
	DurationSeconds int64            `json:"duration_seconds"`
}
type NodeDeliverySummary struct {
	WaitReason        string        `json:"wait_reason,omitempty"`
	Quiescent         bool          `json:"quiescent,omitempty"`
	NodeID            string        `json:"node_id"`
	Phase             string        `json:"phase"`
	Head              string        `json:"head"`
	Checks            []CheckResult `json:"checks,omitempty"`
	SelfReview        bool          `json:"self_review"`
	PullRequestNumber int           `json:"pull_request_number,omitempty"`
}
type Candidate struct {
	DeliveryMigration    *CandidateDeliveryMigrationReceipt `json:"delivery_migration,omitempty"`
	IntegrationHold      *IntegrationHold                   `json:"integration_hold,omitempty"`
	NodeDelivery         *NodeDeliverySummary               `json:"node_delivery,omitempty"`
	ReviewRules          *ReviewRules                       `json:"review_rules,omitempty"`
	Maintainability      string                             `json:"maintainability_advisory,omitempty"`
	PullRequest          *PullRequestStatus                 `json:"pull_request,omitempty"`
	PreparationStopped   bool                               `json:"preparation_stopped,omitempty"`
	CheckPlan            *CheckPlan                         `json:"check_plan,omitempty"`
	CheckRunID           string                             `json:"check_run_id,omitempty"`
	BaselineVersion      int64                              `json:"baseline_version"`
	BaselineDigest       string                             `json:"baseline_digest"`
	ID                   string                             `json:"id"`
	Version              int64                              `json:"version"`
	TaskID               string                             `json:"task_id"`
	SourceRunID          string                             `json:"source_run_id"`
	AuthorizationVersion int64                              `json:"authorization_version"`
	PolicyVersion        int64                              `json:"policy_version"`
	Base                 string                             `json:"base"`
	Head                 string                             `json:"head"`
	Main                 string                             `json:"main"`
	Commit               string                             `json:"commit"`
	State                string                             `json:"state"`
	Detail               string                             `json:"detail"`
	Protected            bool                               `json:"protected"`
	ApprovedCommit       string                             `json:"approved_commit"`
	Review               *Review                            `json:"review,omitempty"`
	Checks               []CheckResult                      `json:"checks"`
	CreatedAt            time.Time                          `json:"created_at"`
}
type Event struct {
	Sequence int64     `json:"sequence"`
	Time     time.Time `json:"time"`
	Actor    string    `json:"actor"`
	Kind     string    `json:"kind"`
	ObjectID string    `json:"object_id"`
	Detail   string    `json:"detail"`
}
type Snapshot struct {
	DispatchDiagnostics      *DispatchDiagnostics      `json:"dispatch_diagnostics,omitempty"`
	DeliveryOutcomeSupported bool                      `json:"delivery_outcome_supported,omitempty"`
	RepairDecisions          map[string]RepairDecision `json:"repair_decisions,omitempty"`
	FixedCandidateHandoffs   []FixedCandidateHandoff   `json:"fixed_candidate_handoffs,omitempty"`
	RepositoryNetworkIssue   *RepositoryNetworkIssue   `json:"repository_network_issue,omitempty"`
	// Center receipt clock at the end of this dashboard snapshot (not the browser clock).
	ServerTime                      *time.Time       `json:"server_time,omitempty"`
	NodeTestsSupported              bool             `json:"node_tests_supported,omitempty"`
	WorkspaceAccess                 *WorkspaceAccess `json:"workspace_access,omitempty"`
	CheckParameterRevisionSupported bool             `json:"check_parameter_revision_supported,omitempty"`
	ScopePreviewSupported           bool             `json:"scope_preview_supported,omitempty"`

	TaskLifecycleRouting bool `json:"task_lifecycle_routing,omitempty"`

	TaskScopeIssues                map[string]ScopePathIssue `json:"task_scope_issues,omitempty"`
	PublicationTransitionSupported bool                      `json:"publication_transition_supported,omitempty"`
	NodeDeliverySupported          bool                      `json:"node_delivery_supported,omitempty"`
	NodeCenterMergeSupported       bool                      `json:"node_center_merge_supported,omitempty"`
	WorkShareRouting               bool                      `json:"work_share_routing,omitempty"`
	WorkShares                     []WorkShare               `json:"work_shares,omitempty"`
	CodexPilotRouting              bool                      `json:"codex_pilot_routing,omitempty"`
	TestSuites                     []TestSuite               `json:"test_suites,omitempty"`
	Initialization                 *Initialization           `json:"initialization,omitempty"`
	Conversations                  []ConversationRequest     `json:"conversations"`
	ConsultationAccount            *ConsultationAccount      `json:"consultation_account,omitempty"`
	Automation                     AutomationSettings        `json:"automation"`
	PlanningDocument               *PlanningDocument         `json:"planning_document"`
	LeaderMessages                 []LeaderMessage           `json:"leader_messages"`
	PlanningRuns                   []PlanningRun             `json:"planning_runs"`
	Decisions                      []Decision                `json:"decisions"`
	ScopeRequests                  []ScopeAssessment         `json:"scope_requests"`
	Blocks                         []BlockItem               `json:"blocks"`
	APIVersion                     string                    `json:"api_version"`
	Project                        *Project                  `json:"project"`
	Requirements                   []Requirement             `json:"requirements"`
	Tasks                          []Task                    `json:"tasks"`
	Runs                           []Run                     `json:"runs"`
	Candidates                     []Candidate               `json:"candidates"`
	Nodes                          []Node                    `json:"nodes"`
	Events                         []Event                   `json:"events"`

	InitializationSourceVerified *bool `json:"initialization_source_verified,omitempty"`
}
type NodeSnapshot struct {
	DispatchDiagnostics    *RunnerDispatchDiagnostics `json:"dispatch_diagnostics,omitempty"`
	RepositoryNetworkIssue *RepositoryNetworkIssue    `json:"repository_network_issue,omitempty"`
	ClaimedPoolsScoped     bool                       `json:"claimed_pools_scoped,omitempty"`
	DeliveryMode           string                     `json:"delivery_mode,omitempty"`
	NodeTestsSupported     bool                       `json:"node_tests_supported,omitempty"`
	WorkspaceAccess        *WorkspaceAccess           `json:"workspace_access,omitempty"`
	HistoricalTaskIDs      []string                   `json:"historical_task_ids,omitempty"`
	AssignedTaskIDs        []string                   `json:"assigned_task_ids,omitempty"`
	Workbench              *RunnerWorkbenchReceipts   `json:"workbench,omitempty"`
	APIVersion             string                     `json:"api_version"`
	Node                   Node                       `json:"node"`
	ProjectName            string                     `json:"project_name"`
	ProjectPaused          bool                       `json:"project_paused"`
	Tasks                  []Task                     `json:"tasks"`
	Runs                   []Run                      `json:"runs"`
	Requirements           []Requirement              `json:"requirements"`
}
type Pairing struct {
	ID        string    `json:"id"`
	CodeHash  string    `json:"code_hash"`
	Name      string    `json:"name"`
	ExpiresAt time.Time `json:"expires_at"`
	Used      bool      `json:"used"`
}
type Credential struct {
	ChatScope string    `json:"chat_scope,omitempty"`
	Name      string    `json:"name,omitempty"`
	Revoked   bool      `json:"revoked,omitempty"`
	CreatedAt time.Time `json:"created_at,omitempty"`
	ID        string    `json:"id"`
	Hash      string    `json:"hash"`
	Role      string    `json:"role"`
	NodeID    string    `json:"node_id"`
}
type Resource struct {
	ID     string `json:"id"`
	TaskID string `json:"task_id"`
}
type Intent struct {
	Publication       *PublicationObservation `json:"publication,omitempty"`
	PublicationMode   string                  `json:"publication_mode,omitempty"`
	PullRequestNumber int                     `json:"pull_request_number,omitempty"`
	ID                string                  `json:"id"`
	CandidateID       string                  `json:"candidate_id"`
	Expected          string                  `json:"expected"`
	Desired           string                  `json:"desired"`
	State             string                  `json:"state"`
	Detail            string                  `json:"detail"`
	CreatedAt         time.Time               `json:"created_at"`
}
type Artifact struct {
	ID        string    `json:"id"`
	RunID     string    `json:"run_id"`
	SHA256    string    `json:"sha256"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

type VersionRequest struct {
	RepairCandidate *RepairCandidateFence `json:"repair_candidate,omitempty"`
	ExpectedVersion int64                 `json:"expected_version"`
}
type ScopeRequest struct {
	ExpectedVersion int64    `json:"expected_version"`
	AllowedPaths    []string `json:"allowed_paths"`
	Reason          string   `json:"reason"`
}
type RegisterRequest struct {
	Code         string       `json:"code"`
	Name         string       `json:"name"`
	Platform     string       `json:"platform"`
	Capacity     int          `json:"capacity"`
	Capabilities []Capability `json:"capabilities"`
}
type RegisterResponse struct {
	NodeID string `json:"node_id"`
	Token  string `json:"token"`
}

// AssignmentContextVersion binds a claimant to the pinned requirement contract.
const AssignmentContextVersion = 1

type ClaimRequest struct {
	DeliveryOutcomeVersion   int `json:"delivery_outcome_version,omitempty"`
	FixedHandoffVersion      int `json:"fixed_handoff_version,omitempty"`
	ScopeContinuationVersion int `json:"scope_continuation_version,omitempty"`

	ExecutionPreflightVersion int                         `json:"execution_preflight_version,omitempty"`
	ExecutionPreflights       []ExecutionPreflightReceipt `json:"execution_preflights,omitempty"`
	NodeDeliveryRepository    string                      `json:"node_delivery_repository,omitempty"`
	NodeCenterMergeVersion    int                         `json:"node_center_merge_version,omitempty"`
	ReviewContractVersion     int                         `json:"review_contract_version,omitempty"`
	ProgressVersion           int                         `json:"progress_version,omitempty"`
	Capabilities              []Capability                `json:"capabilities"`
	AssignmentContextVersion  int                         `json:"assignment_context_version,omitempty"`
	ExecutionIntentVersion    int                         `json:"execution_intent_version,omitempty"`
}
type Assignment struct {
	ReviewEvidence *FixedReviewEvidence `json:"review_evidence,omitempty"`

	ScopeContinuation *ScopeContinuation `json:"scope_continuation,omitempty"`

	ReviewContext          *ReviewContext       `json:"review_context,omitempty"`
	FailureRecoveryVersion int                  `json:"failure_recovery_version,omitempty"`
	FailureContext         *FailureContext      `json:"failure_context,omitempty"`
	Requirements           []RequirementContext `json:"requirements,omitempty"`
	Baseline               *Baseline            `json:"baseline,omitempty"`
	GoalContext            *GoalContext         `json:"goal_context,omitempty"`
	Run                    Run                  `json:"run"`
	Task                   Task                 `json:"task"`
	Project                Project              `json:"project"`
	Candidate              *Candidate           `json:"candidate,omitempty"`
	InputURL               string               `json:"input_url"`
	HeartbeatSeconds       int                  `json:"heartbeat_seconds"`
}
type HeartbeatRequest struct {
	Progress       *ProgressObservation `json:"progress,omitempty"`
	Generation     int64                `json:"generation"`
	ElapsedSeconds int64                `json:"elapsed_seconds"`
	Detail         string               `json:"detail"`
}
type HeartbeatResponse struct {
	Cancel     bool      `json:"cancel"`
	Reason     string    `json:"reason"`
	LeaseUntil time.Time `json:"lease_until"`
}

// CompletionTerminalFailure records an explicit execution failure for Owner
// intervention. Neither automatic repair nor automatic retry is authorized.
const CompletionTerminalFailure = "terminal_failure"

type CompleteRequest struct {
	DeliveryOutcome           *DeliveryOutcomeReport     `json:"delivery_outcome,omitempty"`
	ReviewCommandObservations []ReviewCommandObservation `json:"review_command_observations,omitempty"`

	ScopePreservation *ScopePreservationReceipt `json:"scope_preservation,omitempty"`

	ExecutionFailureCode string `json:"execution_failure_code,omitempty"`
	Generation           int64  `json:"generation"`
	ElapsedSeconds       int64  `json:"elapsed_seconds"`
	Status               string `json:"status"`
	Head                 string `json:"head"`
	ArtifactID           string `json:"artifact_id"`
	SessionID            string `json:"session_id"`
	Detail               string `json:"detail"`
	Quiescent            bool   `json:"quiescent"`
	// IntentStatus is a no-grant native stop disposition. It prevents an
	// unavailable scope/block receipt from becoming an ordinary offline retry.
	IntentStatus string  `json:"intent_status,omitempty"`
	Review       *Review `json:"review,omitempty"`
}
type Problem struct {
	ScopeIssue *ScopePathIssue `json:"scope_issue,omitempty"`
	Code       string          `json:"code"`
	Message    string          `json:"message"`
}

var ErrNotFound = errors.New("not found")

type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string        { return e.Message }
func Fail(code, message string) error { return &Error{code, message} }
func ValidateRequirementProposal(r RequirementProposal) error {
	if strings.TrimSpace(r.Title) == "" || strings.TrimSpace(r.Body) == "" {
		return Fail("invalid_input", "需求标题和内容不能为空")
	}
	if !utf8.ValidString(r.Title) || !utf8.ValidString(r.Body) || utf8.RuneCountInString(r.Title) > 200 || len(r.Body) > 64<<10 {
		return Fail("invalid_input", "需求标题最多200个字符，内容最多64 KiB，且必须为有效UTF-8")
	}
	return nil
}

// ValidLiteralBranch checks the name used after refs/heads/ without expanding
// revision or checkout shorthand.
func ValidLiteralBranch(branch string) bool {
	if branch == "" || strings.HasPrefix(branch, "-") || strings.HasSuffix(branch, ".") ||
		strings.Contains(branch, "..") || strings.Contains(branch, "@{") ||
		strings.ContainsAny(branch, "~^:?*[\\") ||
		strings.IndexFunc(branch, func(r rune) bool { return r <= ' ' || r == 0x7f }) >= 0 {
		return false
	}
	for _, part := range strings.Split(branch, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func ValidateProject(p Project) error {
	if e := ValidatePublication(p); e != nil {
		return e
	}
	if strings.TrimSpace(p.Name) == "" || strings.TrimSpace(p.RepositoryURL) == "" {
		return Fail("invalid_input", "项目名称和仓库地址不能为空")
	}
	if p.SourceRepository != "" && (!filepath.IsAbs(p.SourceRepository) || strings.ContainsAny(p.SourceRepository, "\x00\r\n")) {
		return Fail("invalid_input", "analysis source must be a trusted fixed absolute local repository")
	}
	if !filepath.IsAbs(p.RepositoryURL) {
		u, e := url.Parse(p.RepositoryURL)
		if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return Fail("invalid_input", "仓库需要不含凭据的HTTPS地址或中心本机绝对路径")
		}
	}
	if !ValidLiteralBranch(p.TargetBranch) {
		return Fail("invalid_input", "目标分支无效")
	}
	if len(p.Checks) == 0 {
		return Fail("invalid_input", "至少需要一个明确的最低检查，空门禁不能放行")
	}
	for _, c := range p.Checks {
		if c.Name == "" || c.Command == "" || c.TimeoutSeconds <= 0 || c.TimeoutSeconds > 3600 {
			return Fail("invalid_input", "检查必须包含名称、可执行文件和不超过一小时的超时")
		}
		if e := ValidateCheckPaths(c); e != nil {
			return e
		}
	}
	return nil
}

// ValidateTask applies the initial draft/Leader proposal admission envelope.
func ValidateTask(t Task) error {
	return validateTask(t, false)
}

// ValidateStoredTaskBudget preserves an existing task's Owner-approved limits
// when a separate, versioned operation changes its scope but not its budget.
func ValidateStoredTaskBudget(t Task) error {
	return validateTask(t, true)
}

func validateTask(t Task, preserveBudget bool) error {
	if !ValidDeliveryArtifactType(t.ArtifactType) {
		return Fail("invalid_input", "任务成果类型无效")
	}
	if strings.TrimSpace(t.Title) == "" || strings.TrimSpace(t.Description) == "" || strings.TrimSpace(t.Acceptance) == "" || len(t.AllowedPaths) == 0 {
		return Fail("invalid_input", "任务必须包含标题、目标、验收和允许路径")
	}
	if err := ValidateToolID(t.Tool); err != nil {
		return err
	}
	seenRequirements := map[string]bool{}
	for _, id := range t.RequirementIDs {
		if strings.TrimSpace(id) == "" || seenRequirements[id] {
			return Fail("invalid_input", "任务需求 ID 不能为空或重复")
		}
		seenRequirements[id] = true
	}
	if t.BudgetSeconds < 0 || t.BudgetSeconds > MaxTaskBudgetSeconds {
		return Fail("invalid_input", fmt.Sprintf("budget_seconds（累计时限）须为 0 至 %d 秒；0 表示未设累计时限", MaxTaskBudgetSeconds))
	}
	if t.MaxRunSeconds < 0 || t.MaxRunSeconds > MaxRunDurationSeconds {
		return Fail("invalid_input", fmt.Sprintf("max_run_seconds（单 Run 限时）须为 0 至 %d 秒；0 使用默认值", MaxRunDurationSeconds))
	}
	if t.BudgetSeconds > 0 && t.MaxRunSeconds > t.BudgetSeconds {
		return Fail("invalid_input", "max_run_seconds（单 Run 限时）不得超过正数 budget_seconds（累计时限）")
	}
	initialRepairs, initialRetries := MaxTaskRepairs, MaxTaskRetries
	if preserveBudget {
		initialRepairs, initialRetries = MaxOwnerTaskRepairs, MaxOwnerTaskRetries
	}
	if t.MaxRepairs < 0 || t.MaxRepairs > initialRepairs {
		return taskInitialCountError("max_repairs", "自动修复轮数", initialRepairs, MaxOwnerTaskRepairs, preserveBudget)
	}
	if t.MaxRetries < 0 || t.MaxRetries > initialRetries {
		return taskInitialCountError("max_retries", "瞬态重试次数", initialRetries, MaxOwnerTaskRetries, preserveBudget)
	}
	for _, p := range t.AllowedPaths {
		if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || strings.Contains(p, "..") {
			return Fail("invalid_input", fmt.Sprintf("无效路径模式: %s", p))
		}
	}
	return nil
}

func taskInitialCountError(field, label string, maximum, ownerMaximum int, preserveBudget bool) error {
	if preserveBudget {
		return Fail("invalid_input", fmt.Sprintf("%s（%s）已保存上限须为 0 至 %d", field, label, maximum))
	}
	return Fail("invalid_input", fmt.Sprintf("%s（%s）新建上限须为 0 至 %d；初始有限额度适用于新建任务和 Leader 提案。保存草稿后，Owner 可在任务详情「调整预算」单独批准最多 %d 次，且须核对当前版本及执行停止结算", field, label, maximum, ownerMaximum))
}

// ValidateOwnerTaskCount applies a single explicitly supplied budget field.
// Missing fields are never revalidated or changed by a partial amendment.
func ValidateOwnerTaskCount(field, label string, limit, used, maximum int) error {
	if limit < 0 || limit < used || limit > maximum {
		return Fail("invalid_input", fmt.Sprintf("%s（%s）须为 %d 至 %d 的整数，且不得低于已使用次数 %d", field, label, max(0, used), maximum, used))
	}
	return nil
}

type StopConfirmation struct {
	ExpectedVersion int64  `json:"expected_version"`
	Evidence        string `json:"evidence"`
}

// BudgetRequest is a partial Owner amendment. Missing fields preserve their
// existing values; an explicit zero is different from a missing field.
type BudgetRequest struct {
	ExpectedVersion int64  `json:"expected_version"`
	BudgetSeconds   *int64 `json:"budget_seconds,omitempty"`
	MaxRepairs      *int   `json:"max_repairs,omitempty"`
	MaxRetries      *int   `json:"max_retries,omitempty"`
	Reason          string `json:"reason"`
	ClearTimeLimit  bool   `json:"clear_time_limit,omitempty"`
}

// ValidateToolID validates the protocol identifier, not a product whitelist.
// Registration and availability are machine-local facts reported by a Runner.
// Task.Tool uses the canonical capability ID; launch aliases are local metadata.
func ValidateToolID(id string) error {
	if len(id) == 0 || len(id) > 64 || id[0] < 'a' || id[0] > 'z' {
		return Fail("invalid_input", "工具 ID 须以小写字母开头，最多 64 个 ASCII 字符")
	}
	for _, c := range id {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return Fail("invalid_input", "工具 ID 仅支持小写字母、数字、连字符和下划线")
		}
	}
	return nil
}

// ValidateCapabilities limits node-supplied metadata before it reaches state
// or scheduling. False and omitted capabilities never grant execution powers.
func ValidateCapabilities(caps []Capability) error {
	if len(caps) > 64 {
		return Fail("invalid_input", "节点最多可报告 64 个工具")
	}
	seen := make(map[string]bool, len(caps))
	for _, c := range caps {
		if err := ValidateToolID(c.Tool); err != nil {
			return err
		}
		if seen[c.Tool] {
			return Fail("invalid_input", "节点工具 ID 不可重复")
		}
		seen[c.Tool] = true
		if c.ExecutableSource != "" || c.DiscoveryCode != "" {
			if !validateDSHReport(c) {
				return Fail("invalid_input", "DSH 探测来源或类别无效")
			}
		}
		if err := ValidateModelOptions(c.Models); err != nil {
			return err
		}
		if c.ModelDiscovery != "" && c.ModelDiscovery != "reported" && c.ModelDiscovery != "unavailable" && c.ModelDiscovery != "unsupported" {
			return Fail("invalid_input", "invalid model discovery status")
		}
		if len(c.Models) > 0 && c.ModelDiscovery != "reported" {
			return Fail("invalid_input", "models require a successful discovery report")
		}
		if len(c.Version) > 1024 || len(c.Detail) > 4096 || len(c.Protocol) > 64 {
			return Fail("invalid_input", "节点能力元数据超过长度限制")
		}
		if c.Protocol != "" {
			if err := ValidateToolID(c.Protocol); err != nil {
				return err
			}
		}
	}
	return nil
}

// ClaimRetirement confirms that the exact original idempotent claim is sealed
// with no assignment. It grants neither execution nor new claim authority.
type ClaimRetirement struct {
	Key   string `json:"key"`
	State string `json:"state"`
}
