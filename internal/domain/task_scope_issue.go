package domain

// ScopePathIssue is an Owner-facing diagnosis for one submitted path, in
// original array order. Category is independent of current dispatch state.
type ScopePathIssue struct {
	Category string `json:"category"`
	Line     int    `json:"line"`
	Path     string `json:"path"`
	Message  string `json:"message"`
}
type ScopePathError struct {
	Issue ScopePathIssue
}

func (e *ScopePathError) Error() string { return e.Issue.Message }
func (e *ScopePathError) Unwrap() error { return Fail("scope", e.Issue.Message) }
