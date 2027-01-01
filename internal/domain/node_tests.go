package domain

// Node tests are private descriptive definitions. Linked check receipts are
// advisory and never participate in the project's acceptance or merge policy.
type NodeTestDraft struct {
	ID             string `json:"id"`
	TaskID         string `json:"task_id"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	Procedure      string `json:"procedure"`
	ExpectedResult string `json:"expected_result"`
	Enabled        bool   `json:"enabled"`
	RunID          string `json:"run_id,omitempty"`
	CheckName      string `json:"check_name,omitempty"`
	DeliveryID     string `json:"delivery_id,omitempty"`
}
type NodeTestEvidence struct {
	State     string `json:"state"`
	RunID     string `json:"run_id"`
	CheckName string `json:"check_name"`
	Commit    string `json:"commit"`
	Source    string `json:"source"`
}
type NodeTest struct {
	ID             string            `json:"id"`
	TaskID         string            `json:"task_id"`
	Name           string            `json:"name"`
	Description    string            `json:"description"`
	Procedure      string            `json:"procedure"`
	ExpectedResult string            `json:"expected_result"`
	Enabled        bool              `json:"enabled"`
	RunID          string            `json:"run_id,omitempty"`
	CheckName      string            `json:"check_name,omitempty"`
	DeliveryID     string            `json:"delivery_id,omitempty"`
	NodeID         string            `json:"node_id"`
	Version        int64             `json:"version"`
	Evidence       *NodeTestEvidence `json:"evidence,omitempty"`
}
type NodeTestSave struct {
	ExpectedVersion   int64         `json:"expected_version"`
	PermissionVersion int64         `json:"permission_version"`
	Test              NodeTestDraft `json:"test"`
}
type NodeTestPermission struct {
	NodeID  string `json:"node_id"`
	Version int64  `json:"version"`
	Enabled bool   `json:"enabled"`
}
type NodeTestPermissionSave struct {
	ExpectedVersion int64 `json:"expected_version"`
	Enabled         bool  `json:"enabled"`
}
type NodeTestCheckRef struct {
	TaskID     string `json:"task_id"`
	DeliveryID string `json:"delivery_id,omitempty"`
	State      string `json:"state"`
	RunID      string `json:"run_id"`
	CheckName  string `json:"check_name"`
	Commit     string `json:"commit"`
	Source     string `json:"source"`
}

type NodeTestsSnapshot struct {
	Executions []TestExecution    `json:"executions,omitempty"`
	Checks     []NodeTestCheckRef `json:"checks"`
	Permission NodeTestPermission `json:"permission"`
	Tests      []NodeTest         `json:"tests"`
}

// NodeTestExecutionsPage is separate from the bounded test definition catalog.
type NodeTestExecutionsPage struct {
	Permission NodeTestPermission `json:"permission"`
	Executions []TestExecution    `json:"executions"`
	NextCursor string             `json:"next_cursor,omitempty"`
}
