//go:build windows

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"coordica/internal/process"
	"golang.org/x/sys/windows"
)

// Retain existing initialization operator diagnostics while routing every role
// through the same native probe. Never invoke setup, elevation or firewall
// actions; a local installation requiring them fails the bounded probe.
func probeWindowsLeaderSandbox(ctx context.Context, req Request, mode string) error {
	req.Role = "leader"
	report := probeWindowsExecutionSandbox(ctx, req, mode)
	return report.executionError()
}
func probeWindowsExecutionSandbox(ctx context.Context, req Request, mode string) ExecutionPreflight {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return preflightFailure("windows_execution_unready", true)
	}
	// Probe actual cwd with an owned, uniquely named subdirectory. An execution
	// with an unknown process tree retains its evidence rather than deleting it.
	probe, err := createWindowsSandboxSample(req.WorkDir)
	if err != nil {
		return preflightFailure("windows_execution_unready", true)
	}
	profile := ":workspace"
	if isReview(req) {
		profile = ":read-only"
	}
	env := executionEnv(req)
	wantProxy := configuredProxyKeys(env)
	probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	args := []string{"--config", "windows.sandbox=" + codexEffortValue(req.Executable, mode), "sandbox", "-P", profile,
		"--include-managed-config", "--", filepath.Join(system, "cmd.exe"), "/d", "/c", filepath.Join(filepath.Base(probe.Dir), windowsProbeScriptName)}
	out, stderr, result, runErr := process.CollectRaw(probeCtx, process.Spec{Executable: req.Executable, Args: args, Dir: req.WorkDir, Env: env}, 16<<10, 16<<10)
	stopped := !errors.Is(runErr, process.ErrTreeNotStopped) && (result.TreeStopped || result.ExitCode == -1 && runErr != nil)
	if !stopped {
		return preflightFailure("windows_sandbox_probe_failed", false)
	}
	// Start failures have no live tree unless process supervision explicitly
	// returned ErrTreeNotStopped. Stop evidence is otherwise required on success.
	report := assessWindowsProbe(probe, profile, wantProxy, out, stderr, result.TreeStopped && result.ExitCode == 0, runErr)
	if cleanupErr := os.RemoveAll(probe.Dir); cleanupErr != nil && report.Ready {
		report = preflightFailure("windows_execution_unready", true)
	}
	report.Mode, report.Profile = mode, profile
	return report
}
