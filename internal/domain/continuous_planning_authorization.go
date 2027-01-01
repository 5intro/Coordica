package domain

import "time"

// ContinuousPlanningAuthorization is an Owner-confirmed, versioned and
// revocable permission to propose work, never to execute or approve tasks.
// Its rules are standing instructions only inside this exact share and scope.
type ContinuousPlanningAuthorization struct {
	ProjectID                        string           `json:"project_id"`
	WorkShareID                      string           `json:"work_share_id"`
	Version                          int64            `json:"version"`
	Enabled                          bool             `json:"enabled"`
	NodeID                           string           `json:"node_id"`
	WorkShareVersion                 int64            `json:"work_share_version"`
	GoalVersion                      int64            `json:"goal_version"`
	GoalAuthorizationVersion         int64            `json:"goal_authorization_version"`
	BaselineVersion                  int64            `json:"baseline_version"`
	BaselineDigest                   string           `json:"baseline_digest"`
	PolicyVersion                    int64            `json:"policy_version"`
	TestPolicyVersion                int64            `json:"test_policy_version"`
	RequirementIDs                   []string         `json:"requirement_ids"`
	RequirementRevisions             map[string]int64 `json:"requirement_revisions"`
	AllowedPaths                     []string         `json:"allowed_paths"`
	PredecessorTaskIDs               []string         `json:"predecessor_task_ids"`
	PredecessorAuthorizationVersions map[string]int64 `json:"predecessor_authorization_versions"`
	Rules                            string           `json:"rules"`
	Reason                           string           `json:"reason"`
	OwnerID                          string           `json:"owner_id"`
	UpdatedAt                        time.Time        `json:"updated_at"`
}

type ContinuousPlanningAuthorizationRequest struct {
	ExpectedVersion                          int64            `json:"expected_version"`
	Enabled                                  *bool            `json:"enabled"`
	ExpectedWorkShareVersion                 int64            `json:"expected_work_share_version,omitempty"`
	ExpectedNodeID                           string           `json:"expected_node_id,omitempty"`
	ExpectedGoalVersion                      int64            `json:"expected_goal_version,omitempty"`
	ExpectedGoalAuthorizationVersion         int64            `json:"expected_goal_authorization_version,omitempty"`
	ExpectedBaselineVersion                  int64            `json:"expected_baseline_version,omitempty"`
	ExpectedBaselineDigest                   string           `json:"expected_baseline_digest,omitempty"`
	ExpectedPolicyVersion                    int64            `json:"expected_policy_version,omitempty"`
	ExpectedTestPolicyVersion                int64            `json:"expected_test_policy_version,omitempty"`
	RequirementIDs                           []string         `json:"requirement_ids,omitempty"`
	ExpectedRequirementRevisions             map[string]int64 `json:"expected_requirement_revisions,omitempty"`
	AllowedPaths                             []string         `json:"allowed_paths,omitempty"`
	PredecessorTaskIDs                       []string         `json:"predecessor_task_ids,omitempty"`
	ExpectedPredecessorAuthorizationVersions map[string]int64 `json:"expected_predecessor_authorization_versions,omitempty"`
	Rules                                    string           `json:"rules,omitempty"`
	Reason                                   string           `json:"reason"`
}

type ContinuousPlanningAuthorizationStatus struct {
	AuthorizationCurrent       bool                            `json:"authorization_current"`
	Authorization              ContinuousPlanningAuthorization `json:"authorization"`
	Status                     string                          `json:"status"`
	Reason                     string                          `json:"reason"`
	NextStep                   string                          `json:"next_step"`
	RunID                      string                          `json:"run_id,omitempty"`
	RemainingRequirementIDs    []string                        `json:"remaining_requirement_ids,omitempty"`
	EligibleRequirementIDs     []string                        `json:"eligible_requirement_ids"`
	EligiblePredecessorTaskIDs []string                        `json:"eligible_predecessor_task_ids"`
}
