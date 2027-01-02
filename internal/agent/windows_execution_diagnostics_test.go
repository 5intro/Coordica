package agent

import (
	"errors"
	"strings"
	"testing"
)

func TestPreflightApprovalErrorEvenWithCompleteReadReceipt(t *testing.T) {
	sample, err := createWindowsSandboxSample(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stdout := []byte(sample.Marker + "COORDICA_CREATE_DENIED\r\nCOORDICA_OVERWRITE_DENIED\r\n")
	report := assessWindowsProbe(sample, ":read-only", nil, stdout, []byte("approval request failed: fixture-only"), true, nil)
	if report.Ready || report.Code != "windows_command_denied" || !report.TreeStopped || strings.Contains(report.Detail, "fixture-only") {
		t.Fatal("expected denial, got", report.Code)
	}
}

func TestCodexDenialRedactsProxyFromEvent(t *testing.T) {
	req := fixtureRequest(t, "codex", "approval-denied")
	const proxy = "http://only-test-proxy.invalid:3012"
	t.Setenv("HTTPS_PROXY", proxy)
	var leaked bool
	res, err := Execute(t.Context(), req, func(event Event) {
		if strings.Contains(string(event.Data), proxy) {
			leaked = true
		}
	})
	if leaked || res.ExitCode != 0 || !errors.Is(err, ErrExecutionCommandDenied) {
		t.Fatalf("exit=%d denied=%t proxy echoed in event=%t", res.ExitCode, errors.Is(err, ErrExecutionCommandDenied), leaked)
	}
}

func TestCodexProbeVersionNeverPublishesProxyURL(t *testing.T) {
	const proxy = "http://only-test-proxy.invalid:3012"
	req := fixtureRequest(t, "codex", "args")
	t.Setenv("HTTPS_PROXY", proxy)
	t.Setenv("AGENT_TEST_VERSION", "codex-cli 0.180.0\nproxy "+proxy)
	cap := Probe(t.Context(), "codex", req.Executable)
	if strings.Contains(cap.Version+cap.Detail, proxy) {
		t.Fatal("synthetic proxy value leaked through a version report")
	}
}

func TestFormalCodexCommandStartupAndPolicyEvidence(t *testing.T) {
	for _, tc := range []struct{ scenario, code string }{
		{"formal-helper-canceled", "windows_helper_canceled"},
		{"formal-helper-init", "windows_helper_init_failed"},
		{"ordinary-negative", "windows_command_not_started"},
		{"formal-helper-recovered", ""},
		{"formal-policy-mismatch", "windows_approval_policy_mismatch"},
		{"formal-policy-match", ""},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			res, err := Execute(t.Context(), fixtureRequest(t, "codex", tc.scenario), nil)
			if ExecutionFailureCode(err) != tc.code || (tc.code == "") != (err == nil) || !res.TreeStopped {
				t.Fatalf("incorrect formal execution outcome: %+v %v", res, err)
			}
			if res.CommandSucceeded != (tc.scenario == "formal-helper-recovered") {
				t.Fatal("command history must distinguish an observed completed command from outer success")
			}
		})
	}
}
