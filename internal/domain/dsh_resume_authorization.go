package domain

// DSHResumeEvidence is attested by the original paired Runner. The local
// digest covers the assignment, measured Binding and its close and turn facts.
type DSHResumeEvidence struct {
	LinkRevision        int64                 `json:"link_revision"`
	Scope               DSHBindingLinkRequest `json:"scope"`
	NativeSessionDigest string                `json:"native_session_digest"`
	LocalProofDigest    string                `json:"local_proof_digest"`
}

// DSHResumeAuthorization is scoped to one original Center Run and one local Binding.
type DSHResumeAuthorization struct {
	ID        string                  `json:"id"`
	TaskID    string                  `json:"task_id"`
	Evidence  DSHResumeEvidence       `json:"evidence"`
	State     string                  `json:"state"`
	Workbench bool                    `json:"workbench,omitempty"`
	Followup  DSHFollowupConfirmation `json:"followup,omitzero"`
	Result    DSHResumeResult         `json:"result,omitzero"`
}

const (
	DSHResumeEvidenceVerified = "evidence_verified"
	DSHResumeAuthorized       = "authorized"
	DSHResumeClaimed          = "claim_recorded"
	DSHResumeRequested        = "resume_requested"
	DSHResumeDispatchPending  = "resume_pending"
	DSHResumeConfirmed        = "resume_confirmed"
	DSHResumeNotSent          = "resume_not_sent"
	DSHResumeUnknown          = "resume_unknown"
)

type DSHResumeDecision struct {
	EvidenceID           string `json:"evidence_id"`
	ExpectedLinkRevision int64  `json:"expected_link_revision"`
}

type DSHResumeClaim struct {
	AuthorizationID string            `json:"authorization_id"`
	Evidence        DSHResumeEvidence `json:"evidence"`
	Execute         bool              `json:"execute,omitempty"`
	Workbench       bool              `json:"workbench,omitempty"`
}

// DSHResumeResult describes the original paired Runner's durable observation.
// A confirmed operation includes the release of the resumed process.
type DSHResumeResult struct {
	State     string `json:"state"`
	CommandID string `json:"command_id,omitempty"`
	ReleaseID string `json:"release_id,omitempty"`
}

type DSHResumeSettlement struct {
	AuthorizationID string          `json:"authorization_id"`
	Result          DSHResumeResult `json:"result"`
}
