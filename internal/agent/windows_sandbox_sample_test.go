package agent

import (
	"context"
	"coordica/internal/process"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWindowsSandboxProbeRequiresActualFileAndReadWriteEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, profile, scriptReceipt, issue          string
		create, overwrite, wrongMarker, proxyMissing bool
	}{
		{"write", ":workspace", "COORDICA_CREATE_OK\nCOORDICA_OVERWRITE_OK", "", true, true, false, false},
		{"write-spoof", ":workspace", "COORDICA_CREATE_OK\nCOORDICA_OVERWRITE_OK", "windows_sandbox_write_failed", false, false, false, false},
		{"read-only", ":read-only", "COORDICA_CREATE_DENIED\nCOORDICA_OVERWRITE_DENIED", "", false, false, false, false},
		{"read-only-create", ":read-only", "COORDICA_CREATE_DENIED\nCOORDICA_OVERWRITE_DENIED", "windows_sandbox_readonly_violation", true, false, false, false},
		{"read-only-overwrite", ":read-only", "COORDICA_CREATE_DENIED\nCOORDICA_OVERWRITE_DENIED", "windows_sandbox_readonly_violation", false, true, false, false},
		{"wrong-random", ":read-only", "COORDICA_CREATE_DENIED\nCOORDICA_OVERWRITE_DENIED", "windows_sandbox_read_failed", false, false, true, false},
		{"proxy-missing", ":read-only", "COORDICA_CREATE_DENIED\nCOORDICA_OVERWRITE_DENIED", "", false, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sample, err := createWindowsSandboxSample(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			data := []byte(sample.Marker)
			if tc.create {
				if e := os.WriteFile(filepath.Join(sample.Dir, "output.txt"), data, 0600); e != nil {
					t.Fatal(e)
				}
			}
			if tc.overwrite {
				if e := os.WriteFile(filepath.Join(sample.Dir, "existing.txt"), data, 0600); e != nil {
					t.Fatal(e)
				}
			}
			marker := sample.Marker
			if tc.wrongMarker {
				marker = "not-the-current-random-file\r\n"
			}
			proxy := "COORDICA_PROXY_HTTPS_PROXY\r\n"
			if tc.proxyMissing {
				proxy = ""
			}
			wanted := configuredProxyKeys([]string{"HTTPS_PROXY=http://fixture-secret.invalid", "COORDICA_TOKEN=ignored"})
			report := assessWindowsProbe(sample, tc.profile, wanted, []byte(marker+proxy+tc.scriptReceipt), nil, true, nil)
			if tc.issue == "" {
				if !report.Ready || report.Code != "ready" || report.ProxyVisible == tc.proxyMissing || !report.ProxyConfigured || !report.ReadVerified || report.ProxyInheritanceComplete == tc.proxyMissing {
					t.Fatal(report)
				}
			} else if report.Ready || report.Code != tc.issue {
				t.Fatal(report)
			}
			if report.Ready && (report.NetworkState != "not_tested" || report.WriteVerified != (tc.profile == ":workspace") || report.ReadOnlyVerified != (tc.profile == ":read-only")) {
				t.Fatal(report)
			}
			if strings.Contains(report.Detail, "fixture-secret") {
				t.Fatal("raw proxy escaped")
			}
		})
	}
}
func TestWindowsSandboxProbeFailureClassificationsAndStopFence(t *testing.T) {
	sample, err := createWindowsSandboxSample(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ stderr, code string }{
		{"Windows firewall requires interactive configuration: fixture-secret", "windows_network"},
		{"invalid script encoding: fixture-secret", "windows_startup_encoding"},
		{"unknown native failure: fixture-secret", "windows_sandbox_probe_failed"},
	} {
		got := assessWindowsProbe(sample, ":read-only", nil, nil, []byte(tc.stderr), false, errors.New("failed"))
		if got.Ready || !got.TreeStopped || got.Code != tc.code || strings.Contains(got.Detail, "fixture-secret") {
			t.Fatal(got)
		}
	}
	report := preflightFailure("windows_sandbox_probe_failed", false)
	err = report.executionError()
	var typed *ExecutionPreflightError
	if !errors.As(err, &typed) || typed.TreeStopped || !errors.Is(err, ErrExecutionPreflight) || ExecutionFailureCode(err) != report.Code {
		t.Fatal(err)
	}
}
func TestCodexStructuredApprovalFailureCannotBecomeZeroExitSuccess(t *testing.T) {
	for _, scenario := range []string{"approval-denied", "approval-error-item", "approval-turn-failed", "approval-stderr-failed"} {
		t.Run(scenario, func(t *testing.T) {
			req := fixtureRequest(t, "codex", scenario)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			result, err := Execute(ctx, req, nil)
			if result.ExitCode != 0 || !result.TreeStopped || !errors.Is(err, ErrExecutionCommandDenied) ||
				ExecutionFailureCode(err) != "windows_command_denied" || strings.Contains(err.Error(), "fixture private detail") {
				t.Fatalf("tool denial masked as ordinary no-op: %+v %v", result, err)
			}
		})
	}
}

func TestCodexSuccessfulDiagnosticQuotationsDoNotBecomeDenial(t *testing.T) {
	for _, scenario := range []string{"approval-quoted-output", "approval-quoted-stderr", "approval-quoted-prose", "approval-failed-tool", "approval-nonzero-tool"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			result, err := Execute(ctx, fixtureRequest(t, "codex", scenario), nil)
			if err != nil || result.ExitCode != 0 || !result.TreeStopped || result.SessionID == "" {
				t.Fatalf("successful diagnostic quotation rejected: %+v %v", result, err)
			}
		})
	}
}

func TestWindowsSandboxProbeCallerCancellationAndInternalTimeout(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		callerErr, collectErr error
		stopped               bool
	}{
		{"caller cancel", context.Canceled, context.Canceled, true},
		{"caller deadline", context.DeadlineExceeded, context.DeadlineExceeded, true},
		{"caller cancel unknown tree", context.Canceled, errors.Join(context.Canceled, process.ErrTreeNotStopped), false},
		{"internal probe timeout", nil, context.DeadlineExceeded, true},
		{"internal probe timeout unknown tree", nil, errors.Join(context.DeadlineExceeded, process.ErrTreeNotStopped), false},
		{"real environment failure", nil, errors.New("sample failed"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			switch tc.callerErr {
			case context.Canceled:
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			case context.DeadlineExceeded:
				c, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
				defer cancel()
				ctx = c
			}
			report := finishWindowsProbe(ctx, windowsSandboxSample{}, ":workspace", nil, nil, nil, process.Result{ExitCode: -1, TreeStopped: tc.stopped}, tc.collectErr)
			err := report.executionError()
			if report.Ready || report.TreeStopped != tc.stopped || errors.Is(err, process.ErrTreeNotStopped) == tc.stopped {
				t.Fatalf("stop fence lost: %+v %v", report, err)
			}
			if tc.callerErr != nil {
				if !errors.Is(err, tc.callerErr) || ExecutionFailureCode(err) != "" || errors.Is(err, ErrExecutionPreflight) {
					t.Fatalf("caller cancellation misclassified: %+v %v", report, err)
				}
			} else if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
				!errors.Is(err, ErrExecutionPreflight) || ExecutionFailureCode(err) != "windows_sandbox_probe_failed" {
				t.Fatalf("real preflight failure mislabeled: %+v %v", report, err)
			}
		})
	}
}

func TestCodexRecoveredWorkspaceFailuresAreNotHostDiagnostics(t *testing.T) {
	for _, scenario := range []string{"workspace-network-recovered", "workspace-encoding-recovered"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			result, err := Execute(ctx, fixtureRequest(t, "codex", scenario), nil)
			if err != nil || result.ExitCode != 0 || !result.TreeStopped || result.OutputText != "done" {
				t.Fatalf("ordinary workspace failure poisoned recovered turn: %+v %v", result, err)
			}
		})
	}
}
func TestCodexStructuredHostAndTerminalProtocolFailures(t *testing.T) {
	for _, tc := range []struct{ scenario, code string }{
		{"host-encoding-error", "windows_startup_encoding"},
		{"host-network-terminal", "windows_network"},
		{"host-network-process-exit", "windows_network"},
		{"workspace-network-terminal", ""},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			result, err := Execute(ctx, fixtureRequest(t, "codex", tc.scenario), nil)
			if err == nil || !result.TreeStopped || ExecutionFailureCode(err) != tc.code || strings.Contains(err.Error(), "fixture private detail") {
				t.Fatalf("incorrect structured/terminal classification: %+v %v", result, err)
			}
		})
	}
}
