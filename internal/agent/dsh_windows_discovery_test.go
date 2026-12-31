//go:build windows

package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func copyDSHFixture(t *testing.T, target string) {
	t.Helper()
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(exe)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(target, data, 0700); e != nil {
		t.Fatal(e)
	}
}
func syntheticDSHDesktop(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "DeepSeek Harness")
	path := filepath.Join(root, dshDesktopCLI)
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	copyDSHFixture(t, filepath.Join(root, "DeepSeek Harness.exe"))
	if e := os.WriteFile(filepath.Join(root, "resources", "app.asar"), []byte("synthetic package"), 0600); e != nil {
		t.Fatal(e)
	}
	script := "@echo off\r\nsetlocal DisableDelayedExpansion\r\nset \"ELECTRON_RUN_AS_NODE=1\"\r\n" + `"%~dp0..\..\..\..\DeepSeek Harness.exe" --expose-internals "%~dp0..\..\..\app.asar\dsh\node_modules\@deepseek-ai\dsh-desktop-host\lib\cli.js" %*` + "\r\nexit /b %errorlevel%\r\n"
	if e := os.WriteFile(path, []byte(script), 0600); e != nil {
		t.Fatal(e)
	}
	return path
}
func syntheticDSHNPM(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "npm bin")
	packageDir := filepath.Join(root, "node_modules", "@deepseek-ai", "dsh")
	if e := os.MkdirAll(filepath.Join(packageDir, "bin"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(packageDir, "package.json"), []byte(`{"name":"@deepseek-ai/dsh","bin":{"dsh":"bin/cli.js"}}`), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(packageDir, "bin", "cli.js"), []byte("synthetic entry"), 0600); e != nil {
		t.Fatal(e)
	}
	copyDSHFixture(t, filepath.Join(root, "fixture.exe"))
	path := filepath.Join(root, "dsh.cmd")
	script := "@echo off\r\n" + `"%~dp0fixture.exe" "%~dp0node_modules\@deepseek-ai\dsh\bin\cli.js" %*` + "\r\nexit /b %errorlevel%\r\n"
	if e := os.WriteFile(path, []byte(script), 0600); e != nil {
		t.Fatal(e)
	}
	return path
}
func TestWindowsDSHDiscoveryFromOfficialDesktopAndActualPATH(t *testing.T) {
	fixtureRequest(t, "dsh", "unused")
	t.Setenv("AGENT_TEST_MODEL_PROTOCOL", "acp")
	t.Setenv("AGENT_TEST_VERSION", "dsh 1.1.0")
	t.Setenv("PATHEXT", ".EXE;.CMD")
	log := filepath.Join(t.TempDir(), "methods")
	t.Setenv("AGENT_TEST_SESSION_LOG", log)
	// All resolution candidates are synthetic. Never query this test host's
	// actual Desktop registry installation or start its installed CLI.
	desktop := syntheticDSHDesktop(t)
	npm := syntheticDSHNPM(t)
	registry := DefaultRegistry()
	registry.dshDesktopCandidates = func() []string { return []string{desktop} }
	t.Setenv("PATH", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cap := registry.DiscoverTool(ctx, "dsh", "")
	if !cap.Available || cap.Executable != desktop || cap.ExecutableSource != "desktop" || cap.DiscoveryCode != "startup_environment_stale" ||
		cap.Version != "1.1.0" || cap.ModelDiscovery != "reported" || len(cap.Models) == 0 || cap.DiscoveryTreeUnknown {
		t.Fatal(cap)
	}
	// The actual process PATH/extension precedence wins over Desktop fallback.
	t.Setenv("PATH", filepath.Dir(npm))
	cap = registry.DiscoverTool(ctx, "dsh", "")
	if !cap.Available || cap.Executable != npm || cap.ExecutableSource != "path" || cap.DiscoveryCode != "ready" || len(cap.Models) == 0 {
		t.Fatal(cap)
	}
	// Explicit valid/invalid overrides never silently substitute another CLI.
	cap = registry.DiscoverTool(ctx, "dsh", desktop)
	if !cap.Available || cap.ExecutableSource != "explicit" || cap.Executable != desktop {
		t.Fatal(cap)
	}
	cap = registry.Probe(ctx, "dsh", filepath.Join(t.TempDir(), "missing-dsh.cmd"))
	if cap.Available || cap.DiscoveryCode != "explicit_unavailable" || cap.Executable != "" {
		t.Fatal(cap)
	}
	data, e := os.ReadFile(log)
	if e != nil || !strings.Contains(string(data), "initialize") || strings.Contains(string(data), "session/prompt") {
		t.Fatal("unexpected ACP protocol fixture activity", e)
	}
}
func TestWindowsDSHDiscoveryRejectsUnknownPATHAndDistinctProbeFailures(t *testing.T) {
	fixtureRequest(t, "dsh", "unused")
	t.Setenv("AGENT_TEST_MODEL_PROTOCOL", "acp")
	t.Setenv("AGENT_TEST_VERSION", "dsh 1.1.0")
	t.Setenv("PATHEXT", ".EXE;.CMD")
	desktop := syntheticDSHDesktop(t)
	registry := DefaultRegistry()
	registry.dshDesktopCandidates = func() []string { return []string{desktop} }
	unknown := t.TempDir()
	// It must not be launched simply because an executable has a matching name.
	if e := os.WriteFile(filepath.Join(unknown, "dsh.cmd"), []byte("@echo off\r\nexit /b 0\r\n"), 0600); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", unknown)
	cap := registry.Probe(context.Background(), "dsh", "")
	if cap.Available || cap.DiscoveryCode != "path_unsupported" || cap.ExecutableSource != "path" {
		t.Fatal(cap)
	}
	t.Setenv("PATH", t.TempDir())
	registry.dshDesktopCandidates = func() []string { return nil }
	cap = registry.Probe(context.Background(), "dsh", "")
	if cap.Available || cap.DiscoveryCode != "entry_not_found" {
		t.Fatal(cap)
	}
	cap = registry.Probe(context.Background(), "dsh", filepath.Join(t.TempDir(), "bad&name.cmd"))
	if cap.Available || cap.DiscoveryCode != "path_unsupported" || cap.ExecutableSource != "explicit" {
		t.Fatal(cap)
	}
	for _, tc := range []struct{ name, key, value, code string }{
		{"empty-version", "AGENT_TEST_DSH_EMPTY_VERSION", "1", "version_failed"},
		{"handshake", "AGENT_TEST_RESUME", "missing", "acp_handshake_failed"},
		{"catalog", "AGENT_TEST_NEW_REPLY", "rejected", "acp_catalog_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			fixtureRequest(t, "dsh", "unused")
			current := DefaultRegistry()
			// Explicit fixture path: no host PATH/registry fallback.
			cap := current.DiscoverTool(context.Background(), "dsh", desktop)
			if cap.Available || !cap.Installed || cap.ExecutableSource != "explicit" || cap.DiscoveryCode != tc.code || cap.DiscoveryTreeUnknown {
				t.Fatal(cap)
			}
			if tc.name != "empty-version" && cap.Version != "1.1.0" {
				t.Fatal(cap)
			}
		})
	}
}
