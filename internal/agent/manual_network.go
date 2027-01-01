package agent

import (
	"context"
	"os"
	"runtime"
	"time"

	"coordica/internal/networkconfig"
)

// ProbeNativeSandboxTransport is explicitly initiated from the local settings
// page. It never launches a model or modifies the host firewall/sandbox.
func ProbeNativeSandboxTransport(ctx context.Context, executable, dataDir string) networkconfig.ProbeResult {
	out := networkconfig.ProbeResult{Component: networkconfig.Sandbox, Stage: "native_sandbox_https", Code: "unsupported", CheckedAt: time.Now().UTC()}
	if runtime.GOOS != "windows" {
		return out
	}
	dir, err := os.MkdirTemp(dataDir, "network-sandbox-")
	if err != nil {
		out.Code = "configuration"
		return out
	}
	req := Request{Role: "review", Tool: "codex", Executable: executable, WorkDir: dir, nativeNetworkProbe: true}
	report := Preflight(ctx, req)
	if report.TreeStopped {
		_ = os.RemoveAll(dir)
	}
	if !report.Ready {
		out.Code = report.Code
		if out.Code == "" {
			out.Code = "sandbox_unverified"
		}
		return out
	}
	out.Code = report.NetworkState
	return out
}
