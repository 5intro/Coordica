package domain

// DSHResumeEvidence is attested by the original paired Runner. The local
// digest covers the assignment, measured Binding and its close and turn facts.
type DSHResumeEvidence struct {
	LinkRevision        int64                 `json:"link_revision"`
	Scope               DSHBindingLinkRequest `json:"scope"`
	NativeSessionDigest string                `json:"native_session_digest"`
	LocalProofDigest    string                `json:"local_proof_digest"`
}

// DSHResumeAuthorization is a Center record. Its claim is not consumed by
// scheduling or a native command in this slice.
type DSHResumeAuthorization struct {
	ID       string            `json:"id"`
	TaskID   string            `json:"task_id"`
	Evidence DSHResumeEvidence `json:"evidence"`
	State    string            `json:"state"`
}

const (
	DSHResumeEvidenceVerified = "evidence_verified"
	DSHResumeAuthorized       = "authorized"
	DSHResumeClaimed          = "claim_recorded"
)

type DSHResumeDecision struct {
	EvidenceID           string `json:"evidence_id"`
	ExpectedLinkRevision int64  `json:"expected_link_revision"`
}

type DSHResumeClaim struct {
	AuthorizationID string            `json:"authorization_id"`
	Evidence        DSHResumeEvidence `json:"evidence"`
}
