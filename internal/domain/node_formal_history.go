package domain

import "time"

// Negotiated additive telemetry. It does not affect claim receipts, scheduling,
// approval, process-stop evidence, or task execution budgets.
const FormalHistoryHeader = "X-Coordica-Formal-History"

type NodeFormalObservation struct {
	Source              string    `json:"source"` // task or diagnostic
	Stage               string    `json:"stage"`
	EvidenceSource      string    `json:"evidence_source"`
	Code                string    `json:"code"`
	ObservedAt          time.Time `json:"observed_at"`
	RunID               string    `json:"run_id,omitempty"`
	RecoveryRunID       string    `json:"recovery_run_id,omitempty"`
	CommandVerified     bool      `json:"command_verified"`
	InternalExit        *int      `json:"internal_exit,omitempty"`
	ProcessExit         *int      `json:"process_exit,omitempty"`
	TreeStopped         bool      `json:"tree_stopped"`
	ApprovalObservation string    `json:"approval_observation,omitempty"`
	Ready               bool      `json:"ready"`
}
type NodeFormalHistory struct {
	Role            string                 `json:"role"`
	LastTaskFailure *NodeFormalObservation `json:"last_task_failure,omitempty"`
	LastDiagnostic  *NodeFormalObservation `json:"last_diagnostic,omitempty"`
}

func SafeFormalHistoryStage(stage string) string {
	switch stage {
	case "cli_launch", "basic_preflight", "formal_command", "approval_policy", "formal_process", "formal_verification":
		return stage
	default:
		return "unknown"
	}
}
func SafeFormalHistoryEvidenceSource(source string) string {
	switch source {
	case "process_start", "basic_preflight", "command_event", "tool_error", "turn_context", "process_wait", "formal_probe":
		return source
	default:
		return "unknown"
	}
}
func SafeFormalHistoryCode(code string) string {
	switch code {
	case "ready", "windows_helper_timeout", "formal_execution_timeout", "formal_execution_canceled", "formal_stop_unconfirmed", "formal_process_nonzero", "windows_helper_canceled", "windows_helper_init_failed", "windows_command_not_started", "windows_approval_policy_mismatch", "windows_command_denied", "windows_execution_unready", "windows_sandbox_probe_failed", "windows_network", "windows_proxy_inheritance", "windows_sandbox_read_failed", "windows_sandbox_write_failed", "windows_sandbox_read_only_failed", "formal_execution_failed", "formal_command_failed", "formal_command_unverified", "formal_basic_unverified", "formal_approval_unverified", "formal_configuration_changed", "diagnostic_unavailable", "unsupported", "caller_canceled", "caller_timeout":
		return code
	default:
		return "unknown"
	}
}
func SafeFormalHistoryApproval(v string) string {
	switch v {
	case "not_reported", "matches", "mismatch":
		return v
	default:
		return ""
	}
}

// Display only. An omitted or malformed earlier record cannot be upgraded to
// a current claim proof. Exit codes are bounded process observations, not
// arbitrary machine output.
func ValidNodeFormalObservation(v *NodeFormalObservation, source string, now time.Time) bool {
	if v == nil {
		return true
	}
	if v.Source != source || v.ObservedAt.IsZero() || v.ObservedAt.Year() < 2000 || v.ObservedAt.After(now.Add(time.Hour)) || SafeFormalHistoryStage(v.Stage) != v.Stage || SafeFormalHistoryEvidenceSource(v.EvidenceSource) != v.EvidenceSource || SafeFormalHistoryCode(v.Code) != v.Code || SafeFormalHistoryApproval(v.ApprovalObservation) != v.ApprovalObservation {
		return false
	}
	validExit := func(x *int) bool { return x == nil || int64(*x) >= -2147483648 && int64(*x) <= 4294967295 }
	if !validExit(v.ProcessExit) || !validExit(v.InternalExit) {
		return false
	}
	if source == "task" {
		if !ChatIdentifier.MatchString(v.RunID) || v.RecoveryRunID != "" || v.Ready {
			return false
		}
		switch v.Code {
		case "windows_helper_timeout", "windows_helper_canceled", "windows_helper_init_failed", "windows_command_not_started", "windows_approval_policy_mismatch":
			return true
		}
		return false
	}
	return source == "diagnostic" && v.RunID == "" && (!v.Ready || v.Code == "ready" && v.TreeStopped && v.CommandVerified) && (v.Code != "ready" || v.Ready) && (v.RecoveryRunID == "" || v.Ready && ChatIdentifier.MatchString(v.RecoveryRunID))
}
