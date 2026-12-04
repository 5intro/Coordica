package domain

// DSHBindingLinkRequest names the exact Center assignment and the proposed
// Runner-local binding. These selectors do not authorize an execution.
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
	TaskID     string                    `json:"task_id"`
	Scope      DSHBindingLinkRequest     `json:"scope"`
	Status     string                    `json:"status"`
	Revision   int64                     `json:"revision"`
	Correction *DSHBindingLinkCorrection `json:"correction,omitempty"`
}

const DSHBindingLinkPending = "pending_runner_evidence"

// DSHBindingLinkCorrection is the Runner's proposal for this link revision.
// The Owner confirms this proposal by ID without submitting Binding selectors.
type DSHBindingLinkCorrection struct {
	ID    string                `json:"id"`
	Scope DSHBindingLinkRequest `json:"scope"`
}

type DSHBindingLinkCorrectionReport struct {
	ExpectedRevision    int64                 `json:"expected_revision"`
	Scope               DSHBindingLinkRequest `json:"scope"`
	NativeSessionDigest string                `json:"native_session_digest"`
}

type DSHBindingLinkCorrectionConfirm struct {
	ExpectedRevision int64  `json:"expected_revision"`
	CorrectionID     string `json:"correction_id"`
}
