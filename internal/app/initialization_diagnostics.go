package app

import "strings"

// The receipt may contain private adapter/command output. Only this finite
// classification and numeric accounting are projected; never forward raw text.
func initFailureCode(r initializationReceipt, timedOut, cancelled, malformed, authorized, unchanged bool) (string, string) {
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
	case r.Outcome.FailureCode == "windows_sandbox_unverified":
		return "sandbox", "leader"
	case r.Outcome.Error != "" && stage == "source_read":
		return "source_read", stage
	case r.Outcome.Error != "" && stage == "snapshot_prepare":
		return "snapshot_prepare", stage
	case r.Outcome.Error != "" && stage == "source_reconcile":
		return "source_read", stage
	case !unchanged:
		return "source_changed", "validation"
	case r.Outcome.Error != "" && strings.Contains(strings.ToLower(r.Outcome.Error), "approval request failed"):
		return "approval", stage
	case r.Outcome.Error != "":
		return "leader_failed", stage
	case malformed:
		return "malformed_result", "validation"
	default:
		return "stale_policy", "validation"
	}
}
