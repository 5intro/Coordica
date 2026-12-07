package domain

// The dispatch is distinct from the earlier input preparation and resource hold.
// Its durable public projection contains identifiers and digests only.
type DSHFollowupDispatch struct {
	ID               string              `json:"id"`
	State            string              `json:"state"`
	TargetGeneration int64               `json:"target_generation"`
	OpenCommandID    string              `json:"open_command_id,omitempty"`
	TakenAtMS        int64               `json:"taken_at_ms,omitempty"`
	ChargedSeconds   int64               `json:"charged_seconds,omitempty"`
	Receipt          DSHFollowupTerminal `json:"receipt,omitzero"`
}

const (
	DSHResourcesCommitted = "reserved_dispatch_possible"
	DSHResourcesSettled   = "settled_from_receipt"
	DSHDispatchRequested  = "awaiting_original_runner"
	DSHDispatchTaken      = "handoff_unknown"
	DSHDispatchOpening    = "resume_intent"
	DSHDispatchSending    = "prompt_intent"
	DSHDispatchSettled    = "settled"
	DSHDispatchUnknown    = "outcome_unknown"
	DSHDispatchCancelled  = "withdrawn_after_take"
	DSHDispatchWithdrawn  = "withdrawn_unsent"
)

type DSHDispatchDecision struct {
	ConfirmationID string `json:"confirmation_id"`
	HoldID         string `json:"hold_id"`
	InputSHA256    string `json:"input_sha256"`
	Input          string `json:"input"`
}

type DSHDispatchClaim struct {
	DispatchID       string            `json:"dispatch_id"`
	ConfirmationID   string            `json:"confirmation_id"`
	HoldID           string            `json:"hold_id"`
	InputSHA256      string            `json:"input_sha256"`
	Evidence         DSHResumeEvidence `json:"evidence"`
	TargetGeneration int64             `json:"target_generation"`
}

type DSHDispatchCommand struct {
	Claim         DSHDispatchClaim `json:"claim"`
	OpenCommandID string           `json:"open_command_id"`
}

type DSHFollowupTerminal struct {
	Status          string `json:"status"`
	NativeRequestID int64  `json:"native_request_id,omitempty"`
	ReleaseID       string `json:"release_id,omitempty"`
	OutputSHA256    string `json:"output_sha256,omitempty"`
	UsedSeconds     int64  `json:"used_seconds,omitempty"`
}
type DSHDispatchReport struct {
	Command DSHDispatchCommand  `json:"command"`
	Receipt DSHFollowupTerminal `json:"receipt"`
}

func (r DSHResumeAuthorization) DispatchClaim() DSHDispatchClaim {
	f := r.Followup
	return DSHDispatchClaim{DispatchID: f.Dispatch.ID, ConfirmationID: f.ID, HoldID: f.ResourceHold.ID, InputSHA256: f.InputSHA256,
		Evidence: r.Evidence, TargetGeneration: f.Dispatch.TargetGeneration}
}
