package agent

import (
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
