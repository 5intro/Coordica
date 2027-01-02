package domain

import "time"

// IntegrationHold is an operational observation of the exact immutable candidate.
// It changes neither candidate authority nor the task's code or retry budget.
type IntegrationHold struct {
	CandidateID         string                  `json:"candidate_id"`
	CandidateVersion    int64                   `json:"candidate_version"`
	Commit              string                  `json:"commit"`
	Stage               string                  `json:"stage"`
	Code                string                  `json:"code"`
	Message             string                  `json:"message"`
	LastAttempt         time.Time               `json:"last_attempt"`
	RetryAt             time.Time               `json:"retry_at"`
	Failures            int                     `json:"failures"`
	SharedRepository    bool                    `json:"shared_repository,omitempty"`
	IntentID            string                  `json:"intent_id,omitempty"`
	BlockingCandidateID string                  `json:"blocking_candidate_id,omitempty"`
	DependencyTaskID    string                  `json:"dependency_task_id,omitempty"`
	Publication         *PublicationObservation `json:"publication,omitempty"`
}

// PublicationObservation is durable evidence, not authority to replay a push.
// A missing attempt marker on a legacy or interrupted intent means unknown,
// never zero. ObservedCommit remains the last positively read ref, not a live ref.
type PublicationObservation struct {
	ExpectedCommit    string     `json:"expected_commit"`
	DesiredCommit     string     `json:"desired_commit"`
	ObservedCommit    string     `json:"observed_commit,omitempty"`
	ObservedAt        *time.Time `json:"observed_at,omitempty"`
	LastReconcileAt   *time.Time `json:"last_reconcile_at,omitempty"`
	ReconcileAttempts int        `json:"reconcile_attempts"`
	PushAttempts      *int       `json:"push_attempts,omitempty"`
}
