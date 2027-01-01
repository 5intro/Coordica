package app

import (
	"errors"
	"strings"
)

// The receipt may contain private adapter/command output. Only this finite
// classification and numeric accounting are projected; never forward raw text.
func initFailureCode(r initializationReceipt, timedOut, cancelled bool, decodeErr error, authorized, unchanged bool) (string, string) {
	stage := r.FailureStage
	switch stage {
	case "source_read", "snapshot_prepare", "leader", "source_reconcile":
	default:
		stage = "unknown"
	}
	switch {
	case cancelled:
		return "cancelled", stage
	case timedOut:
		return "timeout", stage
	case !authorized:
		return "authorization", "validation"
	case r.Outcome.Error != "" && stage == "source_read":
		return "source_read", stage
	case r.Outcome.Error != "" && stage == "snapshot_prepare":
		return "snapshot_prepare", stage
	case r.Outcome.Error != "" && stage == "source_reconcile":
		return "source_read", stage
	case !unchanged:
		return "source_changed", "validation"
	case stage == "leader" && initializationEnvironmentCode(r.Outcome.FailureCode) != "":
		return initializationEnvironmentCode(r.Outcome.FailureCode), stage
	case r.Outcome.Error != "" && strings.Contains(strings.ToLower(r.Outcome.Error), "approval request failed"):
		return "approval", stage
	case r.Outcome.Error != "" || r.Outcome.FailureCode != "":
		return "leader_failed", stage
	case errors.Is(decodeErr, errInitializationReadEvidence):
		return "missing_read_evidence", "validation"
	case decodeErr != nil:
		return "malformed_result", "validation"
	default:
		return "stale_policy", "validation"
	}
}

// Only allow fixed categories from the adapter, never arbitrary diagnostics.
func initializationEnvironmentCode(code string) string {
	switch code {
	case "windows_sandbox_unverified", "windows_sandbox_probe_failed":
		return "sandbox"
	case "windows_sandbox_config", "windows_sandbox_proxy_config":
		return "sandbox_configuration"
	case "windows_sandbox_read_failed", "windows_sandbox_write_failed":
		return "sandbox_access"
	case "windows_sandbox_readonly_violation":
		return "sandbox_readonly_violation"
	case "windows_startup_encoding":
		return "startup_encoding"
	case "windows_network":
		return "network"
	case "windows_execution_unready":
		return "execution_environment"
	case "windows_command_denied":
		return "approval"
	default:
		return ""
	}
}
