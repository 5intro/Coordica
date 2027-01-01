package domain

import "time"

// IntegrationHold is an operational observation of the exact immutable candidate.
// It changes neither candidate authority nor the task's code or retry budget.
type IntegrationHold struct {
	CandidateID      string    `json:"candidate_id"`
	CandidateVersion int64     `json:"candidate_version"`
	Commit           string    `json:"commit"`
	Stage            string    `json:"stage"`
	Code             string    `json:"code"`
	Message          string    `json:"message"`
	LastAttempt      time.Time `json:"last_attempt"`
	RetryAt          time.Time `json:"retry_at"`
	Failures         int       `json:"failures"`
	SharedRepository bool      `json:"shared_repository,omitempty"`
	IntentID         string    `json:"intent_id,omitempty"`
}
