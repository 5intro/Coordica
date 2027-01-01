package domain

// RepairDecision is an Owner-only read projection for a stopped task's exact
// rejected candidate. It is an explanation and options list, never execution
// authority or a replacement for an independently versioned budget change.
type RepairDecision struct {
	TaskID               string         `json:"task_id"`
	TaskVersion          int64          `json:"task_version"`
	AuthorizationVersion int64          `json:"authorization_version"`
	CandidateID          string         `json:"candidate_id"`
	CandidateVersion     int64          `json:"candidate_version"`
	CandidateCommit      string         `json:"candidate_commit"`
	SourceRunID          string         `json:"source_run_id"`
	SourceNodeID         string         `json:"source_node_id"`
	ReviewRunID          string         `json:"review_run_id"`
	TargetNodeID         string         `json:"target_node_id"`
	Reason               string         `json:"reason"`
	Message              string         `json:"message"`
	RepairsUsed          int            `json:"repairs_used"`
	MaxRepairs           int            `json:"max_repairs"`
	RemainingRepairs     int            `json:"remaining_repairs"`
	StopConfirmed        bool           `json:"stop_confirmed"`
	AuthorizationCurrent bool           `json:"authorization_current"`
	ReviewVerdict        string         `json:"review_verdict"`
	Inbox                bool           `json:"inbox"`
	Question             string         `json:"question"`
	Recommendation       string         `json:"recommendation"`
	Options              []RepairOption `json:"options"`
}

type RepairOption struct {
	Action    string `json:"action"`
	Label     string `json:"label"`
	Impact    string `json:"impact"`
	Available bool   `json:"available"`
}

// RepairCandidateFence is an optional optimistic fence on the existing Owner
// resume operation. Every field identifies the same candidate, review and
// authorized development node; none authorizes a different node or budget.
type RepairCandidateFence struct {
	CandidateID          string `json:"candidate_id"`
	CandidateVersion     int64  `json:"candidate_version"`
	CandidateCommit      string `json:"candidate_commit"`
	AuthorizationVersion int64  `json:"authorization_version"`
	ReviewRunID          string `json:"review_run_id"`
	TargetNodeID         string `json:"target_node_id"`
}
