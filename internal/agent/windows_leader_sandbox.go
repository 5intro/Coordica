package agent

import (
	"errors"
	"os"
)

var ErrWindowsLeaderSandbox = errors.New("Windows Codex native read-only sandbox could not be verified; check CLI version and installed elevated/unelevated sandbox")

const windowsLeaderSandboxEnv = "COORDICA_CODEX_WINDOWS_SANDBOX"

// Trusted Center-host setup, not model/user prompt data. Never silently fall
// back to another implementation or to unsandboxed execution.
func validateWindowsLeaderSandbox() (string, error) {
	v := os.Getenv(windowsLeaderSandboxEnv)
	if v == "" {
		return "elevated", nil
	}
	if v == "elevated" || v == "unelevated" {
		return v, nil
	}
	return "", ErrWindowsLeaderSandbox
}
func windowsLeaderSandbox() string {
	v, _ := validateWindowsLeaderSandbox()
	return v
}
