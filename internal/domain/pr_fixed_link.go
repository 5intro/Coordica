package domain

import "time"

// A read-only mapping; never an execution, review, repair or publication grant.
type PRFixedCandidateFence struct {
	CardID               string    `json:"card_id"`
	CardVersion          int64     `json:"card_version"`
	ProjectID            string    `json:"project_id"`
	ProjectPolicyVersion int64     `json:"project_policy_version"`
	RepositoryID         int64     `json:"repository_id"`
	Number               int       `json:"number"`
	Head                 string    `json:"head"`
	Base                 string    `json:"base"`
	HeadBranch           string    `json:"head_branch"`
	BaseBranch           string    `json:"base_branch"`
	TaskID               string    `json:"task_id"`
	TaskVersion          int64     `json:"task_version"`
	AuthorizationVersion int64     `json:"authorization_version"`
	CandidateID          string    `json:"candidate_id"`
	CandidateVersion     int64     `json:"candidate_version"`
	SourceRunID          string    `json:"source_run_id"`
	SourceRunVersion     int64     `json:"source_run_version"`
	OriginalNodeID       string    `json:"original_node_id"`
	BindingAt            time.Time `json:"binding_at"`
	Mode                 string    `json:"mode"`
}
type PRFixedCandidateLinkRequest struct {
	Expected PRFixedCandidateFence `json:"expected"`
}
type PRFixedCandidateLinkReceipt struct {
	ID          string                `json:"id"`
	Fence       PRFixedCandidateFence `json:"fence"`
	Actor       string                `json:"actor"`
	ConfirmedAt time.Time             `json:"confirmed_at"`
}

// Diagnostic only; explicitly not an executable grant.
type PRFixedReReviewStatus struct {
	Code             string `json:"code"`
	Message          string `json:"message"`
	ReviewerNodeID   string `json:"reviewer_node_id,omitempty"`
	RetriesUsed      int    `json:"retries_used"`
	RetriesRemaining int    `json:"retries_remaining"`
	LegacyRecovery   string `json:"legacy_recovery,omitempty"`
}

type PRFixedCandidateLinkStatus struct {
	ReReview *PRFixedReReviewStatus `json:"re_review,omitempty"`

	State         string                       `json:"state"`
	Reason        string                       `json:"reason"`
	Proposed      *PRFixedCandidateFence       `json:"proposed,omitempty"`
	Confirmed     *PRFixedCandidateLinkReceipt `json:"confirmed,omitempty"`
	RepairReason  string                       `json:"repair_reason,omitempty"`
	RepairMessage string                       `json:"repair_message,omitempty"`
}
