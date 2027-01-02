package domain

import "time"

// PRReviewAudit is advisory and never gives a task, review or publication grant.
type PRReviewAudit struct {
	CardID                  string                   `json:"card_id"`
	CardVersion             int64                    `json:"card_version"`
	Head                    string                   `json:"head"`
	Base                    string                   `json:"base"`
	CurrentObservation      bool                     `json:"current_observation"`
	ObservedAt              *time.Time               `json:"observed_at,omitempty"`
	NextStep                string                   `json:"next_step"`
	ReviewPolicyMet         bool                     `json:"review_policy_met"`
	PolicyReasons           []string                 `json:"policy_reasons"`
	FormalApprovalProof     string                   `json:"formal_approval_proof"`
	FormalApprovalsVerified int                      `json:"formal_approvals_verified"`
	ApprovalEventsObserved  int                      `json:"approval_events_observed"`
	IndependentNode         bool                     `json:"independent_node"`
	TrustedCloud            bool                     `json:"trusted_cloud"`
	ProviderReports         []PRReviewProviderReport `json:"provider_reports"`
	BoundTaskID             string                   `json:"bound_task_id,omitempty"`
	BoundNodeID             string                   `json:"bound_node_id,omitempty"`
	FixedCandidateID        string                   `json:"fixed_candidate_id,omitempty"`
	LocalReceiptState       string                   `json:"local_receipt_state"`
	LocalReviewNodeID       string                   `json:"local_review_node_id,omitempty"`
	Issues                  []PRReviewIssueView      `json:"issues"`
	IssueNext               int64                    `json:"issue_next,omitempty"`
	Events                  []PRReviewIssueEvent     `json:"events"`
	EventNext               int64                    `json:"event_next,omitempty"`
	UnlinkedInlineComments  int                      `json:"unlinked_inline_comments"`
	HumanRequestAvailable   bool                     `json:"human_request_available"`
	HumanRequest            *PRReviewHumanRequest    `json:"human_request,omitempty"`
}
type PRReviewProviderReport struct {
	Provider          string `json:"provider"`
	Kind              string `json:"kind"`
	State             string `json:"state"`
	ReportID          int64  `json:"report_id,omitempty"`
	CheckID           int64  `json:"check_id,omitempty"`
	URL               string `json:"url,omitempty"`
	HeadProofVerified bool   `json:"head_proof_verified"`
	BaseProofVerified bool   `json:"base_proof_verified"`
}

// Stable thread metadata is not a verified code defect. A missing comment on
// later reads does not establish resolution or reopening.
type PRReviewIssue struct {
	ID              string    `json:"id"`
	CardID          string    `json:"card_id"`
	Version         int64     `json:"version"`
	ThreadID        int64     `json:"thread_id"`
	Episode         int64     `json:"episode"`
	AuthorID        int64     `json:"author_id"`
	Path            string    `json:"path,omitempty"`
	Line            int       `json:"line,omitempty"`
	SourceURL       string    `json:"source_url"`
	CommentCount    int       `json:"comment_count"`
	FirstHead       string    `json:"first_head"`
	FirstBase       string    `json:"first_base"`
	LastHead        string    `json:"last_head"`
	LastBase        string    `json:"last_base"`
	FirstObservedAt time.Time `json:"first_observed_at"`
	LastObservedAt  time.Time `json:"last_observed_at"`
	MetadataDigest  string    `json:"metadata_digest"`
}
type PRReviewIssueView struct {
	PRReviewIssue
	State              string `json:"state"`
	RepairState        string `json:"repair_state"`
	ReservationPreview string `json:"reservation_preview,omitempty"`
}
type PRReviewIssueEvent struct {
	CardID         string    `json:"card_id"`
	IssueID        string    `json:"issue_id"`
	IssueVersion   int64     `json:"issue_version"`
	Head           string    `json:"head"`
	Base           string    `json:"base"`
	At             time.Time `json:"at"`
	Kind           string    `json:"kind"`
	CommentCount   int       `json:"comment_count"`
	MetadataDigest string    `json:"metadata_digest"`
}

// Internal workbench request only: it sends nothing to GitHub or a node.
type PRReviewHumanRequest struct {
	ID          string    `json:"id"`
	CardID      string    `json:"card_id"`
	CardVersion int64     `json:"card_version"`
	Head        string    `json:"head"`
	Base        string    `json:"base"`
	At          time.Time `json:"at"`
	Actor       string    `json:"actor"`
	Reason      string    `json:"reason"`
	State       string    `json:"state"`
}
type PRReviewHumanRequestInput struct {
	ExpectedVersion int64  `json:"expected_version"`
	Head            string `json:"head"`
	Base            string `json:"base"`
	Reason          string `json:"reason"`
}
