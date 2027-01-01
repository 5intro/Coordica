package domain

import "time"

// RepositoryNetworkIssue is a redacted observation of the Center's repository
// access, not an execution hold or permission to claim any task.
type RepositoryNetworkIssue struct {
	Operation   string    `json:"operation,omitempty"`
	Stage       string    `json:"stage"`
	Code        string    `json:"code"`
	Message     string    `json:"message"`
	LastAttempt time.Time `json:"last_attempt"`
	RetryAt     time.Time `json:"retry_at"`
	Failures    int       `json:"failures"`
}
