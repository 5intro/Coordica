package domain

import "time"

// The Explorer is an Owner-only read projection; it does not change the
// Runner protocol, task authorization, registered checks or acceptance policy.
type TestSourceEntry struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	Path       string              `json:"path"`
	Language   string              `json:"language"`
	Kind       string              `json:"kind"` // go_test, file
	Line       int                 `json:"line"`
	EndLine    int                 `json:"end_line"`
	ExternalID string              `json:"external_id,omitempty"`
	State      string              `json:"state"` // observed status only
	Evidence   *TestSourceEvidence `json:"evidence,omitempty"`
}
type TestSourceEvidence struct {
	ExecutionID string     `json:"execution_id"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	TaskID      string     `json:"task_id"`
	NodeID      string     `json:"node_id"`
	CheckName   string     `json:"check_name"`
	State       string     `json:"state"`
}
type TestSourceIndex struct {
	Commit       string            `json:"commit"`
	Entries      []TestSourceEntry `json:"entries"`
	OmittedFiles int               `json:"omitted_files"`
	Truncated    bool              `json:"truncated"`
}
type TestSourceFile struct {
	Commit   string `json:"commit"`
	Path     string `json:"path"`
	Language string `json:"language"`
	Digest   string `json:"digest"`
	Text     string `json:"text"`
	Redacted bool   `json:"redacted"`
}

// Only the Owner can start a narrowed diagnostic check, with a current
// registered suite/version. This is deliberately not a full-suite result.
type SourceCaseVerificationRequest struct {
	Commit       string `json:"commit"`
	Path         string `json:"path"`
	CaseID       string `json:"case_id"`
	SuiteID      string `json:"suite_id"`
	SuiteVersion int64  `json:"suite_version"`
	CheckName    string `json:"check_name"`
}
