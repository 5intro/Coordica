package runtime

import (
	"context"
	"errors"
)

var (
	ErrOutcomeUnknown  = errors.New("runtime external outcome is unknown")
	ErrStopUnconfirmed = errors.New("runtime binding stop is unconfirmed")
)

const (
	kindBinding        = "runtime.binding"
	kindBindingRun     = "runtime.binding-run"
	kindBindingCommand = "runtime.binding-command"
)

// BindingConfig is resolved by the trusted host, never from task/context text.
// References and fingerprints do not attest login health or OS isolation.
type BindingConfig struct {
	Target               Target             `json:"target"`
	InstanceConfigRef    string             `json:"instance_config_ref"`
	ProfileRef           string             `json:"profile_ref"`
	WorkspaceFingerprint string             `json:"workspace_fingerprint"`
	ProtocolVersion      string             `json:"protocol_version"`
	ApprovalPolicy       string             `json:"approval_policy"`
	ApprovalsReviewer    string             `json:"approvals_reviewer,omitempty"`
	Sandbox              string             `json:"sandbox"`
	ResumeScope          BindingResumeScope `json:"resume_scope,omitzero"`
}

// BindingResumeScope contains host-verified identities, never caller-provided
// paths or account tokens. The zero value identifies a non-resumable binding.
type BindingResumeScope struct {
	StorageID   string `json:"storage_id"`
	AuthorityID string `json:"authority_id"`
}

type NativeSessionID struct {
	Harness string `json:"harness"`
	Value   string `json:"value"`
}

type Binding struct {
	ID                   string          `json:"id"`
	ApplicationID        string          `json:"application_id"`
	TaskID               string          `json:"task_id"`
	RunID                string          `json:"run_id"`
	RunGeneration        int64           `json:"run_generation"`
	ContextID            string          `json:"context_id"`
	ContextVersion       int64           `json:"context_version"`
	AuthorizationVersion int64           `json:"authorization_version"`
	PrincipalID          string          `json:"principal_id"`
	Config               BindingConfig   `json:"config"`
	Version              int64           `json:"version"`
	Generation           int64           `json:"binding_generation"`
	OwnerID              string          `json:"owner_id"`
	CommandID            string          `json:"command_id"`
	State                string          `json:"state"`
	NativeID             NativeSessionID `json:"native_id"`
	Outcome              string          `json:"outcome"`
	CleanupStopped       bool            `json:"cleanup_stopped"`
}

type BindingCommand struct {
	ID             string         `json:"id"`
	BindingID      string         `json:"binding_id"`
	Generation     int64          `json:"binding_generation"`
	OwnerID        string         `json:"owner_id"`
	Operation      string         `json:"operation"`
	State          string         `json:"state"`
	Observed       NativeCreation `json:"observed"`
	Stop           BindingStop    `json:"stop"`
	PriorReleaseID string         `json:"prior_release_id,omitempty"`
}

type PrepareBindingRequest struct {
	Key             string `json:"key"`
	TaskID          string `json:"task_id"`
	RunID           string `json:"run_id"`
	RunGeneration   int64  `json:"run_generation"`
	ExpectedVersion int64  `json:"expected_task_version"`
}

type BindingRequest struct {
	Key             string `json:"key"`
	BindingID       string `json:"binding_id"`
	ExpectedVersion int64  `json:"expected_version"`
	Generation      int64  `json:"binding_generation"`
}

// NativeCreate contains no task/context body, prompt, Turn or arbitrary method.
type NativeCreate struct {
	BindingID     string
	CommandID     string
	OwnerID       string
	Generation    int64
	TaskID        string
	RunID         string
	RunGeneration int64
	Config        BindingConfig
}

// Outcome is confirmed|rejected|not_sent|unknown. A returned native identity on
// an error is an observed resource, not proof that creation was rejected.
type NativeCreation struct {
	Outcome   string          `json:"outcome"`
	ID        NativeSessionID `json:"id"`
	Effective BindingConfig   `json:"effective"`
}

type BindingStop struct {
	BindingID   string          `json:"binding_id"`
	OwnerID     string          `json:"owner_id"`
	NativeID    NativeSessionID `json:"native_id"`
	TreeStopped bool            `json:"tree_stopped"`
	// SessionClosed requires a native close acknowledgement and natural process
	// tree exit. A cancellation or supervised cleanup cannot report it.
	SessionClosed bool `json:"session_closed,omitempty"`
}

// BindingPort is trusted host wiring. Implementations must scope Stop to this
// exact binding/owner, preserve structured rejection/not-sent facts, and return
// real process-tree evidence. This slice supplies no production harness port.
type BindingPort interface {
	Create(context.Context, NativeCreate) (NativeCreation, error)
	Stop(context.Context, NativeCreate, NativeSessionID) (BindingStop, error)
}

// BindingResumePort may open the saved ID under a verified host scope. A
// successful response must correlate to that exact ID and effective scope.
// This operation does not issue a prompt or substitute an allocation.
type BindingResumePort interface {
	Resume(context.Context, NativeCreate, NativeSessionID) (NativeCreation, error)
}
