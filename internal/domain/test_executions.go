package domain

import "time"

// TestExecution is a read-only projection of persisted checks, not a grant or
// a new acceptance result. Missing legacy timestamps or output stay unknown.
type TestExecution struct {
	ID          string        `json:"id"`
	Source      string        `json:"source"`
	TaskID      string        `json:"task_id"`
	NodeID      string        `json:"node_id"`
	RunID       string        `json:"run_id,omitempty"`
	CandidateID string        `json:"candidate_id,omitempty"`
	Commit      string        `json:"commit"`
	SuiteID     string        `json:"suite_id,omitempty"`
	StartedAt   *time.Time    `json:"started_at,omitempty"`
	CompletedAt *time.Time    `json:"completed_at,omitempty"`
	ObservedAt  *time.Time    `json:"observed_at,omitempty"`
	Execution   string        `json:"execution"`
	Result      string        `json:"result"`
	Detail      string        `json:"detail,omitempty"`
	Checks      []CheckResult `json:"checks"`
}
