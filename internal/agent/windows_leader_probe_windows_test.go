//go:build windows

package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWindowsLeaderNativeProbeUsesPrivateSampleAndFailsClosed(t *testing.T) {
	req := fixtureRequest(t, "codex", "args")
	req.WorkDir = filepath.Join(t.TempDir(), "中文 Snapshot Folder")
	if err := os.Mkdir(req.WorkDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := probeWindowsLeaderSandbox(context.Background(), req, "elevated"); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(req.WorkDir)
	if err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
	req.Executable = filepath.Join(req.WorkDir, "missing-codex.exe")
	if err := probeWindowsLeaderSandbox(context.Background(), req, "elevated"); err == nil {
		t.Fatal("missing native executable accepted")
	}
}

func TestWindowsLeaderNativeProbeSupportedModesNearLongWorkingPath(t *testing.T) {
	t.Setenv("AGENT_TEST_CATALOG", "alternate")
	t.Setenv(windowsLeaderSandboxEnv, "elevated")
	req := fixtureRequest(t, "codex", windowsLeaderFixturePrompt)
	req.WorkDir = filepath.Join(t.TempDir(), "中文 Project With Spaces")
	for len(req.WorkDir) < 180 {
		req.WorkDir = filepath.Join(req.WorkDir, "nested workspace path")
	}
	if err := os.MkdirAll(req.WorkDir, 0700); err != nil {
		t.Fatal(err)
	}

	shim := filepath.Join(t.TempDir(), "npm tools", "codex.cmd")
	if strings.ContainsAny(req.Executable+shim, `"%!^&|<>()`) {
		t.Fatal("fixture executable path not supported by restricted shim")
	}
	if err := os.MkdirAll(filepath.Dir(shim), 0700); err != nil {
		t.Fatal(err)
	}
	body := "@echo off\r\n" + `"` + req.Executable + `" %*` + "\r\nexit /b %errorlevel%\r\n"
	if err := os.WriteFile(shim, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}

	for _, launcher := range []struct{ name, path string }{{"native", req.Executable}, {"cmd", shim}} {
		t.Run(launcher.name, func(t *testing.T) {
			registry := DefaultRegistry()
			def, _ := registry.Resolve("codex")
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cap := registry.Probe(ctx, "codex", launcher.path)
			if !cap.Available {
				t.Fatal(cap)
			}
			models, status := registry.discoverModels(ctx, def, cap)
			if status != "reported" || len(models) != 1 || models[0].ID != "gpt-6-astra" ||
				!slices.Equal(models[0].ReasoningEfforts, []string{"high", "ultra"}) {
				t.Fatalf("fixture catalog mismatch: %s %+v", status, models)
			}
			for _, mode := range []string{"elevated", "unelevated"} {
				t.Run(mode, func(t *testing.T) {
					t.Setenv(windowsLeaderSandboxEnv, mode)
					selected := req
					selected.Executable = launcher.path
					selected.Role = "leader"
					selected.Model = "gpt-6-astra"
					selected.ReasoningEffort = "ultra"
					verifyWindowsLeaderFixtureLaunch(t, registry, selected, mode)
				})
			}
			denied := req
			denied.Executable = launcher.path
			denied.Role = "leader"
			denied.Model = "fixture-choice" // Never advertised by the real protocol fixture.
			denied.ReasoningEffort = "high"
			assertWindowsLeaderFixtureRejected(t, registry, denied)
			denied.Model = "gpt-6-astra"
			denied.ReasoningEffort = "medium" // Real catalog does not offer this effort.
			assertWindowsLeaderFixtureRejected(t, registry, denied)
		})
	}
}

func verifyWindowsLeaderFixtureLaunch(t *testing.T, registry *Registry, req Request, mode string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	result, err := registry.Execute(ctx, req, nil)
	if err != nil || !result.TreeStopped || result.ExitCode != 0 {
		t.Fatal(result, err)
	}
	var args []string
	if err = json.Unmarshal([]byte(result.OutputText), &args); err != nil {
		t.Fatal(err)
	}
	// Check exact argv pairs and order, not just the presence of arguments.
	// Windows batch config quoting differs from a native executable.
	required := [][]string{
		{"--ask-for-approval", "never"},
		{"--model", req.Model},
		{"--config", "windows.sandbox=" + codexEffortValue(req.Executable, mode)},
		{"--config", "approval_policy=" + codexEffortValue(req.Executable, "never")},
		{"--config", "model_reasoning_effort=" + codexEffortValue(req.Executable, req.ReasoningEffort)},
		{"--sandbox", "read-only"},
	}
	after := 0
	for _, pair := range required {
		found := false
		for i := after; i+1 < len(args); i++ {
			if args[i] == pair[0] && args[i+1] == pair[1] {
				after = i + 2
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected ordered argv pair %q in %q", pair, args)
		}
	}
	if slices.Contains(args, "gpt-6.1-sol") || slices.Contains(args, "workspace-write") ||
		slices.Contains(args, "danger-full-access") {
		t.Fatalf("model or sandbox silently replaced: %q", args)
	}
	files, err := os.ReadDir(req.WorkDir)
	if err != nil || len(files) != 0 {
		t.Fatalf("sandbox sample left material in snapshot: %v %v", files, err)
	}
}

func assertWindowsLeaderFixtureRejected(t *testing.T, registry *Registry, req Request) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	started := false
	_, err := registry.Execute(ctx, req, func(e Event) { started = started || e.Type == "process.started" })
	if err == nil || !strings.Contains(err.Error(), "execution model or reasoning effort is no longer supported") || started {
		t.Fatalf("unreported selection was not rejected before model launch: %v (started=%t)", err, started)
	}
}

func TestWindowsCodexPreflightDevelopmentReviewAndProxyPresence(t *testing.T) {
	t.Setenv(windowsLeaderSandboxEnv, "elevated")
	t.Setenv("HTTPS_PROXY", "http://fixture-only-proxy.invalid")
	req := fixtureRequest(t, "codex", "args")
	req.WorkDir = filepath.Join(t.TempDir(), "中文 Runner Worktree")
	if err := os.MkdirAll(req.WorkDir, 0700); err != nil {
		t.Fatal(err)
	}
	registry := DefaultRegistry()
	for _, tc := range []struct{ role, profile, sandbox string }{{"implement", ":workspace", "workspace-write"}, {"review", ":read-only", "read-only"}} {
		t.Run(tc.role, func(t *testing.T) {
			selected := req
			selected.Role = tc.role
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			report := registry.Preflight(ctx, selected)
			if !report.Applicable || !report.Ready || report.Profile != tc.profile || !report.ProxyConfigured || !report.ProxyVisible ||
				strings.Contains(report.Detail, "fixture-only") {
				t.Fatal(report)
			}
			result, err := registry.Execute(ctx, selected, nil)
			if err != nil || !result.TreeStopped || !strings.Contains(result.OutputText, tc.sandbox) {
				t.Fatal(result, err)
			}
			files, e := os.ReadDir(selected.WorkDir)
			if e != nil || len(files) != 0 {
				t.Fatal(files, e)
			}
		})
	}
	t.Setenv(windowsLeaderSandboxEnv, "danger-full-access")
	invalid := registry.Preflight(context.Background(), req)
	if invalid.Ready || invalid.Code != "windows_sandbox_config" || !invalid.TreeStopped {
		t.Fatal(invalid)
	}
}

// Runs the real Windows native process transport with a synthetic Codex CLI,
// not actual model inference or an assertion of real OS sandbox confinement.
func TestWindowsIndependentUpdaterModelAndSandboxProxy(t *testing.T) {
	t.Setenv(windowsLeaderSandboxEnv, "elevated")
	t.Setenv("COORDICA_UPDATE_PROXY_MODE", "custom")
	t.Setenv("COORDICA_UPDATE_HTTPS_PROXY", "http://update-only.invalid:81")
	t.Setenv("COORDICA_MODEL_PROXY_MODE", "custom")
	t.Setenv("COORDICA_MODEL_HTTPS_PROXY", "http://model-only.invalid:82")
	t.Setenv("COORDICA_SANDBOX_PROXY_MODE", "direct")
	req := fixtureRequest(t, "codex", "args")
	req.WorkDir = filepath.Join(t.TempDir(), "中文 independent proxy")
	if err := os.Mkdir(req.WorkDir, 0700); err != nil {
		t.Fatal(err)
	}
	reg := DefaultRegistry()
	for _, role := range []string{"implement", "review"} {
		req.Role = role
		report := reg.Preflight(context.Background(), req)
		if !report.Ready || report.ProxyConfigured || report.ProxyVisible || !report.ProxyInheritanceComplete {
			t.Fatal(report)
		}
		result, err := reg.Execute(context.Background(), req, nil)
		if err != nil || !result.TreeStopped || !strings.Contains(result.OutputText, "shell_environment_policy.filters.HTTPS_PROXY") || strings.Contains(result.OutputText, "update-only") || strings.Contains(result.OutputText, "model-only") {
			t.Fatal(result, err)
		}
	}
}
