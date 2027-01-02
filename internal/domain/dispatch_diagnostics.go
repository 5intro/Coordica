package domain

// A dispatch assessment is a read-only view of the Center's current admission
// gates. Passed gates are not a lease: the actual claim rechecks every gate
// and reads the live Git baseline before an implementation may start.
type DispatchAssessment struct {
	NodeID   string `json:"node_id"`
	Kind     string `json:"kind"`
	Code     string `json:"code"`
	Reason   string `json:"reason"`
	NextStep string `json:"next_step"`
}

// NodeDispatchDiagnostics intentionally contains no other nodes' task IDs,
// requirement IDs, repository paths, or unclaimed task content.
type NodeDispatchDiagnostics struct {
	NodeID        string                `json:"node_id"`
	Implementable int                   `json:"implementable"`
	Reviewable    int                   `json:"reviewable"`
	Reasons       []DispatchReasonCount `json:"reasons"`
	ClaimStage    DispatchAssessment    `json:"claim_stage"`
	ApprovalStage DispatchAssessment    `json:"approval_stage"`
	PlanningStage []DispatchAssessment  `json:"planning_stage"`
}

type DispatchReasonCount struct {
	Code     string `json:"code"`
	Reason   string `json:"reason"`
	NextStep string `json:"next_step"`
	Count    int    `json:"count"`
}

type DispatchDiagnostics struct {
	Nodes []NodeDispatchDiagnostics       `json:"nodes"`
	Tasks map[string][]DispatchAssessment `json:"tasks,omitempty"`
}

// RunnerDispatchDiagnostics has one authenticated node only; it cannot
// accidentally serialize the Owner's node directory.
type RunnerDispatchDiagnostics struct {
	Status          NodeDispatchDiagnostics         `json:"status"`
	TaskAssessments map[string][]DispatchAssessment `json:"task_assessments,omitempty"`
}
