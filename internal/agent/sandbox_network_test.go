package agent

import (
	"strings"
	"testing"
)

func TestSandboxProxyPolicyIsIndependentAndRejectsSecretInArgs(t *testing.T) {
	model := map[string]string{"HTTPS_PROXY": "http://fixture:secret@model.invalid:8080", "HTTP_PROXY": "http://model.invalid"}
	shell := map[string]string{"HTTPS_PROXY": "http://sandbox.invalid:8080", "NO_PROXY": "localhost"}
	args, err := sandboxProxyArgs(model, shell)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(args, " ")
	if !strings.Contains(text, "shell_environment_policy.filters.HTTP_PROXY='exclude'") || !strings.Contains(text, "shell_environment_policy.set.HTTPS_PROXY='http://sandbox.invalid:8080'") || strings.Contains(text, "secret") || strings.Contains(text, "model.invalid") || strings.Contains(text, "network_access") {
		t.Fatal("incorrect separation")
	}
	if _, err = sandboxProxyArgs(model, map[string]string{"HTTPS_PROXY": "http://fixture:secret@sandbox.invalid"}); err == nil {
		t.Fatal("sandbox credential serialized to argv")
	}
}

func TestSandboxManualNetworkFailureIsNotFileIsolationFailure(t *testing.T) {
	s, err := createWindowsSandboxSample(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	out := []byte(s.Marker + "COORDICA_CREATE_DENIED\r\nCOORDICA_OVERWRITE_DENIED\r\nCOORDICA_NETWORK_TLS\r\n")
	report := assessWindowsProbe(s, ":read-only", map[string]bool{"HTTPS_PROXY": true}, out, nil, true, nil)
	if !report.Ready || !report.ReadOnlyVerified || report.ProxyInheritanceComplete || report.NetworkState != "tls" {
		t.Fatal(report)
	}
}
