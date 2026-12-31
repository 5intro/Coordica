package domain

// RunnerWorkbenchReceipts exposes bounded node-scoped metadata, never the
// Owner candidate, planning, audit, or test-policy records and command output.
type RunnerWorkbenchReceipts struct {
	ClaimedRequirements []RunnerClaimedRequirement `json:"claimed_requirements,omitempty"`
	SharedDocuments     []SharedRunnerDocument     `json:"shared_documents,omitempty"`
	Reviews             []RunnerReviewReceipt      `json:"reviews"`
	Documents           []RunnerDocumentReceipt    `json:"documents"`
	Tests               []RunnerTestReceipt        `json:"tests"`
}

// One fixed requirement version actually granted with a node's exact Run.
// This excludes source identity, global relationships and current revisions.
type RunnerClaimedRequirement struct {
	RunID           string `json:"run_id"`
	TaskID          string `json:"task_id"`
	RequirementID   string `json:"requirement_id"`
	ContentRevision int64  `json:"content_revision"`
	State           string `json:"state"`
	Title           string `json:"title"`
	Body            string `json:"body"`
}
type RunnerReviewReceipt struct {
	RunID       string `json:"run_id,omitempty"`
	CandidateID string `json:"candidate_id,omitempty"`
	ID          string `json:"id"`
	TaskID      string `json:"task_id"`
	State       string `json:"state"`
	Commit      string `json:"commit"`
	Verdict     string `json:"verdict,omitempty"`
}
type RunnerDocumentReceipt struct {
	ID            string `json:"id"`
	RequirementID string `json:"requirement_id"`
	Title         string `json:"title"`
	Version       int64  `json:"version"`
}
type RunnerTestReceipt struct {
	ID     string `json:"id"`
	TaskID string `json:"task_id"`
	Commit string `json:"commit"`
	Passed int    `json:"passed"`
	Failed int    `json:"failed"`
}
