package domain

import "time"

// UpdateIssue contains only server-owned finite diagnostics and opaque object
// identifiers. It never contains logs, executable arguments or local paths.
type UpdateIssue struct {
	Code    string `json:"code"`
	Kind    string `json:"kind"`
	ID      string `json:"id,omitempty"`
	TaskID  string `json:"task_id,omitempty"`
	State   string `json:"state,omitempty"`
	Message string `json:"message"`
	Impact  string `json:"impact"`
	Action  string `json:"action"`
}
type UpdateReadiness struct {
	Phase     string        `json:"phase"`
	CheckedAt time.Time     `json:"checked_at"`
	Ready     bool          `json:"ready"`
	Blockers  []UpdateIssue `json:"blockers"`
	Notices   []UpdateIssue `json:"notices"`
}

// UpdateBlocked carries the redacted preflight result across API/lifecycle
// boundaries, not the underlying database, process or filesystem error.
type UpdateBlocked struct{ Readiness UpdateReadiness }

func (e *UpdateBlocked) Error() string {
	return "软件更新安全预检未通过；未更换程序。"
}
