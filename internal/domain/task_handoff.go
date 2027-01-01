package domain

import "time"

const FixedHandoffVersion = 1

// FixedCandidateHandoffRequest is an Owner-confirmed, versioned transfer of
// one immutable candidate, not permission to rebase or broaden its scope.
type FixedCandidateHandoffRequest struct {
	ExpectedVersion     int64  `json:"expected_version"`
	CandidateID         string `json:"candidate_id"`
	CandidateVersion    int64  `json:"candidate_version"`
	ExpectedCommit      string `json:"expected_commit"`
	ExpectedMain        string `json:"expected_main"`
	ExpectedCurrentMain string `json:"expected_current_main,omitempty"`
	TargetNodeID        string `json:"target_node_id"`
	ExtraRepair         bool   `json:"extra_repair"`
	Reason              string `json:"reason"`
}

type FixedCandidateHandoff struct {
	ID                   string    `json:"id"`
	SupersedesID         string    `json:"supersedes_id,omitempty"`
	TaskID               string    `json:"task_id"`
	CandidateID          string    `json:"candidate_id"`
	CandidateVersion     int64     `json:"candidate_version"`
	Commit               string    `json:"commit"`
	Main                 string    `json:"main"`
	ConfirmedMain        string    `json:"confirmed_main,omitempty"`
	MaterializedDigest   string    `json:"materialized_digest,omitempty"`
	SourceRunID          string    `json:"source_run_id"`
	FromNodeID           string    `json:"from_node_id"`
	ToNodeID             string    `json:"to_node_id"`
	AuthorizationVersion int64     `json:"authorization_version"`
	ExtraRepair          bool      `json:"extra_repair"`
	Reason               string    `json:"reason"`
	At                   time.Time `json:"at"`
}

type FixedHandoffPreview struct {
	CandidateID      string   `json:"candidate_id"`
	CandidateVersion int64    `json:"candidate_version"`
	TaskVersion      int64    `json:"task_version"`
	CurrentMain      string   `json:"current_main"`
	CandidateMain    string   `json:"candidate_main"`
	Commit           string   `json:"commit"`
	Paths            []string `json:"paths"`
}

// A second Owner confirmation can update the observed target branch for the
// same already-charged handoff. It never changes its code or repair allowance.
type FixedHandoffReconfirmRequest struct {
	ExpectedVersion     int64  `json:"expected_version"`
	HandoffID           string `json:"handoff_id"`
	ExpectedCurrentMain string `json:"expected_current_main,omitempty"`
	Reason              string `json:"reason,omitempty"`
}
