package domain

// RunnerWorkbenchReceipts exposes bounded node-scoped metadata, never the
// Owner candidate, planning, audit, or test-policy records and command output.
type RunnerWorkbenchReceipts struct {
	SharedDocuments []SharedRunnerDocument  `json:"shared_documents,omitempty"`
	Reviews         []RunnerReviewReceipt   `json:"reviews"`
	Documents       []RunnerDocumentReceipt `json:"documents"`
	Tests           []RunnerTestReceipt     `json:"tests"`
}
type RunnerReviewReceipt struct {
	ID      string `json:"id"`
	TaskID  string `json:"task_id"`
	State   string `json:"state"`
	Commit  string `json:"commit"`
	Verdict string `json:"verdict,omitempty"`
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
