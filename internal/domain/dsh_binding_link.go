package domain

// DSHBindingLinkRequest names the exact Center assignment and the proposed
// Runner-local binding. The binding fields are selectors supplied by the Owner.
type DSHBindingLinkRequest struct {
	RunID             string `json:"run_id"`
	NodeID            string `json:"node_id"`
	TaskVersion       int64  `json:"task_version"`
	RunVersion        int64  `json:"run_version"`
	RunGeneration     int64  `json:"run_generation"`
	BindingID         string `json:"binding_id"`
	BindingVersion    int64  `json:"binding_version"`
	BindingGeneration int64  `json:"binding_generation"`
}

// DSHBindingLink records consent to associate evidence. A link has no
// execution or runtime-ledger permissions.
type DSHBindingLink struct {
	TaskID string                `json:"task_id"`
	Scope  DSHBindingLinkRequest `json:"scope"`
	Status string                `json:"status"`
}
