package domain

import "time"

// PRInspection is an observation-only ledger. Neither a binding nor any
// recorded approval authorizes a Run, push, thread resolution, or merge.
type PRInspectionConfig struct {
	ProjectID       string     `json:"project_id"`
	Version         int64      `json:"version"`
	Enabled         bool       `json:"enabled"`
	IntervalSeconds int        `json:"interval_seconds"`
	Repository      string     `json:"repository"`
	RepositoryID    int64      `json:"repository_id,omitempty"`
	LastAttempt     *time.Time `json:"last_attempt,omitempty"`
	LastSuccess     *time.Time `json:"last_success,omitempty"`
	NextCheck       *time.Time `json:"next_check,omitempty"`
	FailureCode     string     `json:"failure_code,omitempty"`
	Failures        int        `json:"failures"`
	Cursor          int        `json:"cursor"`
}

type PRInspectionSettings struct {
	ExpectedVersion int64 `json:"expected_version"`
	Enabled         bool  `json:"enabled"`
	IntervalSeconds int   `json:"interval_seconds"`
}

type PRInspectionSummary struct {
	RepositoryID     int64     `json:"repository_id"`
	Number           int       `json:"number"`
	URL              string    `json:"url"`
	Title            string    `json:"title"`
	Head             string    `json:"head"`
	Base             string    `json:"base"`
	HeadBranch       string    `json:"head_branch"`
	BaseBranch       string    `json:"base_branch"`
	HeadRepositoryID int64     `json:"head_repository_id,omitempty"`
	AuthorID         int64     `json:"author_id"`
	State            string    `json:"state"`
	Draft            bool      `json:"draft"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type PRInspectionComment struct {
	ID           int64     `json:"id"`
	ThreadID     int64     `json:"thread_id"`
	ReviewID     int64     `json:"review_id,omitempty"`
	AuthorID     int64     `json:"author_id"`
	Commit       string    `json:"commit,omitempty"`
	Path         string    `json:"path,omitempty"`
	Line         int       `json:"line,omitempty"`
	OriginalLine int       `json:"original_line,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
	URL          string    `json:"url"`
	Kind         string    `json:"kind"`
}

type PRInspectionReview struct {
	ID          int64      `json:"id"`
	AuthorID    int64      `json:"author_id"`
	State       string     `json:"state"`
	Commit      string     `json:"commit,omitempty"`
	SubmittedAt *time.Time `json:"submitted_at,omitempty"`
	URL         string     `json:"url"`
}

type PRInspectionRound struct {
	Source         string                `json:"source"`
	ObserverNodeID string                `json:"observer_node_id,omitempty"`
	Head           string                `json:"head"`
	Base           string                `json:"base"`
	ObservedAt     time.Time             `json:"observed_at"`
	Reviews        []PRInspectionReview  `json:"reviews"`
	Comments       []PRInspectionComment `json:"comments"`
	Checks         []RemoteCheck         `json:"checks"`
	ChangedFiles   []string              `json:"changed_files"`
	// REST exposes comment reply IDs, not authoritative resolved/reopened
	// thread state. Do not infer resolution from a missing comment.
	ThreadResolutionVerified bool `json:"thread_resolution_verified"`
}

type PRInspectionBinding struct {
	At     time.Time `json:"at"`
	Actor  string    `json:"actor"`
	TaskID string    `json:"task_id,omitempty"`
	NodeID string    `json:"node_id,omitempty"`
	Reason string    `json:"reason"`
}

type PRInspectionBindingRequest struct {
	ExpectedVersion int64  `json:"expected_version"`
	TaskID          string `json:"task_id,omitempty"`
	NodeID          string `json:"node_id,omitempty"`
	Reason          string `json:"reason"`
}

type PRInspectionEvidenceCounts struct {
	Reviews      int `json:"reviews"`
	Comments     int `json:"comments"`
	Checks       int `json:"checks"`
	ChangedFiles int `json:"changed_files"`
}

type PRInspectionCard struct {
	EvidenceCounts  PRInspectionEvidenceCounts `json:"evidence_counts"`
	ID              string                     `json:"id"`
	ProjectID       string                     `json:"project_id"`
	Version         int64                      `json:"version"`
	Summary         PRInspectionSummary        `json:"summary"`
	Binding         *PRInspectionBinding       `json:"binding,omitempty"`
	LatestRound     *PRInspectionRound         `json:"latest_round,omitempty"`
	EvidenceFailure string                     `json:"evidence_failure,omitempty"`
	EvidenceAttempt *time.Time                 `json:"evidence_attempt,omitempty"`
}

type PRInspectionHistory struct {
	RoundNext   int64                 `json:"round_next,omitempty"`
	BindingNext int64                 `json:"binding_next,omitempty"`
	Card        PRInspectionCard      `json:"card"`
	Rounds      []PRInspectionRound   `json:"rounds"`
	Bindings    []PRInspectionBinding `json:"bindings"`
}

type PRInspectionStatus struct {
	ProjectPaused     bool               `json:"project_paused"`
	Config            PRInspectionConfig `json:"config"`
	AdapterConfigured bool               `json:"adapter_configured"`
	Cards             []PRInspectionCard `json:"cards"`
}
