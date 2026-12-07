package domain

// The enclosing resume receipt binds the confirmation to the original Task,
// Run, node, release generation, native session and local proof. No state in
// this handoff is evidence of a native prompt or an execution lease.
type DSHFollowupConfirmation struct {
	Dispatch     DSHFollowupDispatch     `json:"dispatch,omitzero"`
	ResourceHold DSHFollowupResourceHold `json:"resource_hold,omitzero"`
	ExpiresAtMS  int64                   `json:"expires_at_ms,omitempty"`
	ID           string                  `json:"id"`
	InputSHA256  string                  `json:"input_sha256"`
	State        string                  `json:"state"`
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

// A reservation can be withdrawn only while no dispatch intent exists.
type DSHFollowupResourceHold struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Seconds int64  `json:"seconds"`
	UntilMS int64  `json:"until_ms"`
}

const (
	DSHResourcesHeld        = "reserved_no_send"
	DSHResourcesReleased    = "released_unsent"
	DSHResourcesExpired     = "expired_unsent"
	DSHResourcesInvalidated = "invalidated_unsent"
	MaxDSHFollowupSeconds   = 60
)

type DSHFollowupResourceRequest struct {
	ConfirmationID string `json:"confirmation_id"`
	InputSHA256    string `json:"input_sha256"`
	Seconds        int64  `json:"seconds"`
}
type DSHFollowupResourceRelease struct {
	ConfirmationID string `json:"confirmation_id"`
	HoldID         string `json:"hold_id"`
}
