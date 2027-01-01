package gitops

import (
	"context"
	"coordica/internal/process"
	"errors"
	"strings"
	"testing"
)

func TestNetworkFailuresRedactTransportDetails(t *testing.T) {
	for _, tc := range []struct{ message, code string }{
		{"fatal: SSL certificate problem: self-signed certificate", "tls"},
		{"fatal: schannel: SEC_E_UNTRUSTED_ROOT", "tls"},
		{"fatal: unable to access: The requested URL returned error: 407", "proxy"},
		{"fatal: Could not resolve proxy: proxy.invalid", "proxy"},
		{"fatal: could not read Username for 'https://account@host.invalid': terminal prompts disabled", "git_auth"},
		{"remote: Invalid username or token. Authentication failed", "git_auth"},
		{"fatal: unable to access: Failed to connect to host", "network"},
	} {
		err := gitCommandFailure(context.Background(), "fetch", []byte(tc.message+" fixture-secret"), process.Result{ExitCode: 128}, errors.New("exit status 128"))
		code, detail := NetworkFailure(err)
		if code != tc.code || detail == "" || strings.Contains(err.Error(), "fixture-secret") || strings.Contains(detail, "fixture-secret") {
			t.Fatalf("bad safe classification %s: %s %s", tc.code, code, err)
		}
	}
}
