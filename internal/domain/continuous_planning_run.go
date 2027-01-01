package domain

// ContinuousPlanningRunBinding is the immutable, one-requirement planning
// event. It does not authorize the execution of a resulting draft.
type ContinuousPlanningRunBinding struct {
	WorkShareID                      string                           `json:"work_share_id"`
	AuthorizationVersion             int64                            `json:"authorization_version"`
	NodeID                           string                           `json:"node_id"`
	RequirementID                    string                           `json:"requirement_id"`
	PredecessorTaskIDs               []string                         `json:"predecessor_task_ids"`
	PredecessorAuthorizationVersions map[string]int64                 `json:"predecessor_authorization_versions"`
	AcceptancePlanPin                *ContinuousPlanningAcceptancePin `json:"acceptance_plan_pin,omitempty"`
}

// A non-nil pin records whether the formal plan existed at event creation.
// A nil legacy pin is unknown, not proof of absence.
type ContinuousPlanningAcceptancePin struct {
	Exists   bool   `json:"exists"`
	Revision int64  `json:"revision"`
	Version  int64  `json:"version"`
	Digest   string `json:"digest,omitempty"`
}

// ContinuousPlanningStatus exposes the server-derived reason and next step,
// not a model's assertion that work is ready.
type ContinuousPlanningStatus struct {
	WorkShareID             string   `json:"work_share_id"`
	AuthorizationVersion    int64    `json:"authorization_version"`
	NodeID                  string   `json:"node_id"`
	Status                  string   `json:"status"`
	Reason                  string   `json:"reason"`
	NextStep                string   `json:"next_step"`
	RunID                   string   `json:"run_id,omitempty"`
	RemainingRequirementIDs []string `json:"remaining_requirement_ids"`
}
