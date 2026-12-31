package domain

type TaskScopePreviewRequest struct {
	TaskID          string   `json:"task_id,omitempty"`
	ExpectedVersion int64    `json:"expected_version,omitempty"`
	AllowedPaths    []string `json:"allowed_paths"`
}
type ScopeImpactWarning struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Detail string `json:"detail"`
}
type ScopeCheckMatch struct {
	Name    string   `json:"name"`
	Paths   []string `json:"paths"`
	Matched bool     `json:"matched"`
	Detail  string   `json:"detail"`
}
type ScopeConflict struct {
	Path   string `json:"path"`
	TaskID string `json:"task_id"`
	Detail string `json:"detail"`
}
type TaskScopePreview struct {
	Paths        []string             `json:"paths"`
	Warnings     []ScopeImpactWarning `json:"warnings"`
	BlockedPaths []string             `json:"blocked_paths"`
	Complete     bool                 `json:"complete"`
	Issues       []ScopePathIssue     `json:"issues,omitempty"`
	AddedPaths   []string             `json:"added_paths,omitempty"`
	RemovedPaths []string             `json:"removed_paths,omitempty"`
	CheckMatches []ScopeCheckMatch    `json:"check_matches,omitempty"`
	Conflicts    []ScopeConflict      `json:"conflicts,omitempty"`
	BaseCommit   string               `json:"base_commit,omitempty"`
}
