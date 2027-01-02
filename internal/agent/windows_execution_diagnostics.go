package agent

import (
	"encoding/json"
	"errors"
	"strings"
)

// Recognize bounded tool/CLI diagnostics, never model prose. Return only a
// fixed category; the source text may include private proxy details.
func windowsDiagnosticCode(value string) string {
	for _, line := range strings.Split(value, "\n") {
		text := strings.ToLower(strings.TrimSpace(line))
		text = strings.TrimPrefix(text, "error: ")
		switch {
		case strings.HasPrefix(text, "approval request failed"), strings.HasPrefix(text, "command denied by sandbox"),
			strings.HasPrefix(text, "command rejected by sandbox"), strings.HasPrefix(text, "sandbox approval failed"):
			return "windows_command_denied"
		case strings.Contains(text, "windows firewall"), strings.Contains(text, "firewall prompt"),
			strings.Contains(text, "connection refused"), strings.Contains(text, "network is unreachable"),
			strings.Contains(text, "failed to connect"), strings.Contains(text, "could not resolve host"),
			strings.Contains(text, "proxy connection failed"), strings.Contains(text, "request timed out"):
			return "windows_network"
		case strings.Contains(text, "invalid utf-8"), strings.Contains(text, "invalid utf8"),
			strings.Contains(text, "invalid script encoding"), strings.Contains(text, "not recognized as an internal or external command"),
			strings.Contains(text, "is not recognized as the name of a cmdlet"):
			return "windows_startup_encoding"
		}
	}
	return ""
}
func executionDiagnostic(code string) error {
	switch code {
	case "windows_command_denied":
		return ErrExecutionCommandDenied
	case "windows_network":
		return ErrExecutionNetwork
	case "windows_startup_encoding":
		return ErrExecutionStartupEncoding
	}
	return nil
}
func mergeExecutionDiagnostic(previous, current error) error {
	if current == nil {
		return previous
	}
	if previous == nil || errors.Is(current, ErrExecutionCommandDenied) || errors.Is(current, ErrExecutionStartupEncoding) {
		return current
	}
	return previous
}

// The negative exit code is the structured command failure signal. The
// helper tags refine that signal; command stdout alone cannot imply a host
// error, and ordinary positive exit codes remain ordinary command failures.
func codexHelperFailure(output string) string {
	for _, line := range strings.Split(output, "\n") {
		text := strings.ToLower(strings.TrimSpace(line))
		switch {
		case strings.Contains(text, "orchestrator_helper_timeout"), strings.Contains(text, "setup helper timed out"), strings.Contains(text, "helper initialization timed out"):
			return "windows_helper_timeout"
		case strings.Contains(text, "orchestrator_helper_launch_canceled"), strings.Contains(text, "helper") && (strings.Contains(text, "1223") || strings.Contains(text, "operation was canceled by the user")):
			return "windows_helper_canceled"
		case strings.Contains(text, "orchestrator_helper_exit_nonzero"), strings.Contains(text, "setup helper exited with status"):
			return "windows_helper_init_failed"
		}
	}
	return ""
}
func codexFormalCommandFailure(output string) string {
	if code := codexHelperFailure(output); code != "" {
		return code
	}
	return "windows_command_not_started"
}

func codexApprovalObservation(direct, payload json.RawMessage) string {
	observed := ""
	if len(payload) > 0 {
		var fields struct {
			ApprovalPolicy json.RawMessage `json:"approval_policy"`
		}
		if json.Unmarshal(payload, &fields) == nil && len(fields.ApprovalPolicy) > 0 {
			observed = codexApprovalObservation(fields.ApprovalPolicy, nil)
		}
	}
	var policy string
	if json.Unmarshal(direct, &policy) == nil {
		switch policy {
		case "never":
			if observed != "mismatch" {
				observed = "matches"
			}
		case "on-request", "on-failure", "untrusted", "unless-trusted":
			observed = "mismatch"
		}
	}
	return observed
}
