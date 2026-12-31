package domain

import "time"

// Accepted proposals form an append-only series of project document supplements.
// DocumentVersion here never denotes a planning goal or an execution baseline.
type DocumentProposalDecision struct {
	Action          string    `json:"action"`
	ActorID         string    `json:"actor_id"`
	DecidedAt       time.Time `json:"decided_at"`
	DocumentVersion int64     `json:"document_version"`
}

type DocumentProposal struct {
	ID                   string                          `json:"id"`
	Version              int64                           `json:"version"`
	ProjectID            string                          `json:"project_id"`
	LeaderRunID          string                          `json:"leader_run_id"`
	LeaderGeneration     int64                           `json:"leader_generation"`
	LeaderAttempt        int                             `json:"leader_attempt"`
	GoalVersion          int64                           `json:"goal_version"`
	AuthorizationVersion int64                           `json:"authorization_version"`
	BaselineVersion      int64                           `json:"baseline_version"`
	BaselineDigest       string                          `json:"baseline_digest"`
	Source               InitializationRequirementSource `json:"source"`
	BaseDocumentVersion  int64                           `json:"base_document_version"`
	Title                string                          `json:"title"`
	Body                 string                          `json:"body"`
	Reason               string                          `json:"reason"`
	Impact               string                          `json:"impact"`
	Digest               string                          `json:"digest"`
	CreatedAt            time.Time                       `json:"created_at"`
	State                string                          `json:"state"`
	Current              bool                            `json:"current"` // Computed at read time for pending proposals.
	Decision             *DocumentProposalDecision       `json:"decision,omitempty"`
}

type DocumentProposals struct {
	Shares          []DocumentShare    `json:"shares,omitempty"`
	ProjectID       string             `json:"project_id"`
	DocumentVersion int64              `json:"document_version"`
	Proposals       []DocumentProposal `json:"proposals"`
}

type DocumentProposalDecisionRequest struct {
	ProjectID       string `json:"project_id"`
	ProposalID      string `json:"proposal_id"`
	ExpectedVersion int64  `json:"expected_version"`
	Digest          string `json:"digest"`
	Action          string `json:"action"`
}

const DocumentProposalPurpose = "document_proposal"

// The caller selects an observed requirement, never the body, tool or authority.
type DocumentGenerationRequest struct {
	ProjectID            string        `json:"project_id"`
	GoalVersion          int64         `json:"goal_version"`
	AuthorizationVersion int64         `json:"authorization_version"`
	AutomationVersion    int64         `json:"automation_version"`
	BaselineVersion      int64         `json:"baseline_version"`
	BaselineDigest       string        `json:"baseline_digest"`
	BaseDocumentVersion  int64         `json:"base_document_version"`
	Source               WorkReference `json:"source"`
}

type DocumentBinding struct {
	Source              InitializationRequirementSource `json:"source"`
	BaseDocumentVersion int64                           `json:"base_document_version"`
}

// DocumentInstructions is a native Leader result, not a request or a grant.
// Center supplies the source identity and assembles the cited draft.
type DocumentInstructions struct {
	SourceSHA256 string `json:"source_sha256"`
	Title        string `json:"title"`
	Summary      string `json:"summary"`
	Excerpt      string `json:"excerpt"`
	Reason       string `json:"reason"`
	Impact       string `json:"impact"`
}
