package domain

import "time"

// FixedReviewEvidence is a read-only projection of Center receipts, never a
// permission, assertion of business acceptance or substitute for the review.
type FixedReviewEvidence struct {
	CandidateID          string                `json:"candidate_id"`
	Commit               string                `json:"commit"`
	SourceHead           string                `json:"source_head"`
	AuthorizationVersion int64                 `json:"authorization_version"`
	PolicyVersion        int64                 `json:"policy_version"`
	TestPolicyVersion    int64                 `json:"test_policy_version"`
	CheckPlanDigest      string                `json:"check_plan_digest"`
	Source               *ReviewRunEvidence    `json:"source,omitempty"`
	Validation           *ReviewRunEvidence    `json:"validation,omitempty"`
	Checks               []ReviewCheckEvidence `json:"checks,omitempty"`
	ExpectedChecks       int                   `json:"expected_checks"`
	OmittedChecks        int                   `json:"omitted_checks"`
	Missing              []string              `json:"missing"`
}

type ReviewRunEvidence struct {
	ID         string     `json:"id"`
	Generation int64      `json:"generation"`
	State      string     `json:"state"`
	Quiescent  bool       `json:"quiescent"`
	Base       string     `json:"base"`
	Head       string     `json:"head"`
	FinishedAt *time.Time `json:"finished_at"`
}

type ReviewCheckEvidence struct {
	Index                 int      `json:"index"`
	Name                  string   `json:"name"`
	Command               string   `json:"command"`
	Args                  []string `json:"args"`
	Passed                bool     `json:"passed"`
	ExitCode              int      `json:"exit_code"`
	OutputPreview         string   `json:"output_preview"`
	StoredOutputSHA256    string   `json:"stored_output_sha256"`
	StoredOutputBytes     int      `json:"stored_output_bytes"`
	PreviewIncomplete     bool     `json:"preview_incomplete"`
	CaptureMayBeTruncated bool     `json:"capture_may_be_truncated"`
}

// ReviewEvidenceFile is a bounded expanded, redacted view of the same
// validation receipt. It is delivered only to the current review lease.
type ReviewEvidenceFile struct {
	ReviewRunID string              `json:"review_run_id"`
	Generation  int64               `json:"generation"`
	Evidence    FixedReviewEvidence `json:"evidence"`
}

const MaxReviewEvidenceFileBytes = 1 << 20
