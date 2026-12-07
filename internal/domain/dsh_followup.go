package domain

// The enclosing resume receipt binds the confirmation to the original Task,
// Run, node, release generation, native session and local proof. No state in
// this handoff is evidence of a native prompt or an execution lease.
type DSHFollowupConfirmation struct {
	ExpiresAtMS int64  `json:"expires_at_ms,omitempty"`
	ID          string `json:"id"`
	InputSHA256 string `json:"input_sha256"`
	State       string `json:"state"`
}

const (
	DSHFollowupPrepareRequested = "prepare_requested"
	DSHFollowupPrepareTaken     = "prepare_receipt_unknown"
	DSHFollowupPrepared         = "prepared_no_send"
	DSHFollowupTimedOut         = "prepare_expired"
	DSHFollowupAuthorized       = "input_authorized"
	DSHFollowupClaimed          = "input_claimed_no_send"
	DSHFollowupRevoked          = "input_revoked"
	DSHFollowupExpired          = "input_expired"
)

type DSHFollowupDecision struct {
	PrepareOnly          bool   `json:"prepare_only,omitempty"`
	EvidenceID           string `json:"evidence_id"`
	ExpectedLinkRevision int64  `json:"expected_link_revision"`
	InputSHA256          string `json:"input_sha256"`
	Input                string `json:"input"`
}

type DSHFollowupReference struct {
	ConfirmationID string `json:"confirmation_id"`
	InputSHA256    string `json:"input_sha256"`
}

type DSHFollowupClaim struct {
	PrepareOnly    bool              `json:"prepare_only,omitempty"`
	ConfirmationID string            `json:"confirmation_id"`
	InputSHA256    string            `json:"input_sha256"`
	Evidence       DSHResumeEvidence `json:"evidence"`
}

type DSHFollowupDelivery struct {
	Authorization DSHResumeAuthorization `json:"authorization"`
	Input         string                 `json:"input"`
}
