package domain

const DeliveryOutcomeContractVersion = 1

type DeliveryOutcomeReport struct {
	Outcome                string   `json:"outcome"`
	LastSuccessfulStep     string   `json:"last_successful_step,omitempty"`
	RemainingItems         []string `json:"remaining_items"`
	DiagnosticCode         string   `json:"diagnostic_code,omitempty"`
	Diagnosis              string   `json:"diagnosis,omitempty"`
	ContinuationConditions []string `json:"continuation_conditions"`
	ProcessExitCode        *int     `json:"process_exit_code,omitempty"`
	ProcessState           string   `json:"process_state,omitempty"`
	ArtifactState          string   `json:"artifact_state,omitempty"`
	ChangedFiles           *int     `json:"changed_files,omitempty"`
}

type DeliveryOutcomeStatus struct {
	Outcome                string                 `json:"outcome"`
	SourceRunID            string                 `json:"source_run_id"`
	OriginalNodeID         string                 `json:"original_node_id"`
	ArtifactID             string                 `json:"artifact_id,omitempty"`
	ArtifactState          string                 `json:"artifact_state"`
	Head                   string                 `json:"head,omitempty"`
	Base                   string                 `json:"base"`
	OriginalBase           string                 `json:"original_base"`
	FrozenMain             string                 `json:"frozen_main,omitempty"`
	Report                 *DeliveryOutcomeReport `json:"report,omitempty"`
	Reason                 string                 `json:"reason"`
	Holding                bool                   `json:"holding"`
	CanResume              bool                   `json:"can_resume"`
	CanVerify              bool                   `json:"can_verify,omitempty"`
	NeedsOwnerVerification bool                   `json:"needs_owner_verification"`
	ContinuationState      string                 `json:"continuation_state,omitempty"`
	ResumeAuthorized       bool                   `json:"resume_authorized,omitempty"`
	ResumeMain             string                 `json:"resume_main,omitempty"`
	ResumeDigest           string                 `json:"resume_digest,omitempty"`
}

type DeliveryResumeRequest struct {
	ExpectedVersion int64  `json:"expected_version"`
	SourceRunID     string `json:"source_run_id"`
	ExpectedHead    string `json:"expected_head"`
	Reason          string `json:"reason"`
}

// DeliveryResumePreview is a point-in-time read-only verification; the
// subsequent owner grant independently rechecks the same fields.
type DeliveryResumePreview struct {
	TaskVersion        int64  `json:"task_version"`
	SourceRunID        string `json:"source_run_id"`
	OriginalNodeID     string `json:"original_node_id"`
	FrozenMain         string `json:"frozen_main"`
	WorkInput          string `json:"work_input"`
	Head               string `json:"head"`
	MaterializedDigest string `json:"materialized_digest"`
}

func ValidDeliveryArtifactType(v string) bool {
	return v == "" || v == "implementation" || v == "document"
}
