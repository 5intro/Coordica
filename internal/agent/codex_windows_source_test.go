//go:build windows

package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const fixturePublisher = "abcdefghijklm"

func fixtureCodexAppx(t *testing.T, root, version string, exe bool) codexAppxPackage {
	t.Helper()
	arch := "x64"
	if runtime.GOARCH == "arm64" {
		arch = "arm64"
	} else if runtime.GOARCH == "386" {
		arch = "x86"
	}
	full := "OpenAI.Codex_" + version + "_" + arch + "__" + fixturePublisher
	dir := filepath.Join(root, "WindowsApps", full)
	cli := filepath.Join(dir, codexPackageCLI)
	if exe {
		if err := os.MkdirAll(filepath.Dir(cli), 0700); err != nil {
			t.Fatal(err)
		}
		src, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		bytes, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(cli, bytes, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return codexAppxPackage{Name: codexPackageName, PackageFullName: full, PackageFamilyName: codexPackageName + "_" + fixturePublisher, InstallLocation: dir, Version: version, Architecture: arch, SignatureKind: "Store", Status: "Ok"}
}

func TestCodexPackageFollowsTwoUpdatesWithoutRestartOrPATHRefresh(t *testing.T) {
	t.Setenv("COORDICA_AGENT_FIXTURE", "1")
	t.Setenv("AGENT_TEST_VERSION", "codex-cli 0.180.0-alpha.5.1")
	root := t.TempDir()
	a := fixtureCodexAppx(t, root, "10.1.0.0", true)
	b := fixtureCodexAppx(t, root, "10.2.0.0", true)
	c := fixtureCodexAppx(t, root, "10.10.0.0", true)
	r := DefaultRegistry()
	current := []codexAppxPackage{a}
	r.codexAppxQuery = func(context.Context) codexPackageObservation { return codexPackageObservation{packages: current} }
	old := filepath.Join(a.InstallLocation, codexPackageCLI)
	t.Setenv("PATH", a.InstallLocation+";"+os.Getenv("PATH"))
	for _, explicit := range []string{"", old} {
		got := r.Probe(t.Context(), "codex", explicit)
		if !got.Available || got.Executable != old || got.DesktopVersion != a.Version {
			t.Fatalf("initial source: %+v", got)
		}
	}
	// First update deletes the old executable, while the original persisted
	// absolute choice and the process PATH remain unchanged.
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	current = []codexAppxPackage{b}
	expected := filepath.Join(b.InstallLocation, codexPackageCLI)
	for _, explicit := range []string{"", old} {
		got := r.Probe(t.Context(), "codex", explicit)
		if !got.Available || got.Executable != expected {
			t.Fatalf("first update: %+v", got)
		}
	}
	// Second update leaves the previous directory and executable behind.
	// Only current registration is eligible, not the stale filesystem/PATH.
	current = []codexAppxPackage{c}
	actual := r.ResolveLocalExecutableContext(t.Context(), "codex", old, true)
	expected = filepath.Join(c.InstallLocation, codexPackageCLI)
	if actual.Path != expected || actual.DesktopVersion != c.Version {
		t.Fatal(actual)
	}
	for _, explicit := range []string{"", old} {
		got := r.Probe(t.Context(), "codex", explicit)
		if !got.Available || got.Executable != expected {
			t.Fatalf("second update: %+v", got)
		}
	}
	// The actual adapter uses the same resolver for the original saved
	// path, with the fixture's real native Windows process and sandbox argv.
	req := fixtureRequest(t, "codex", "args")
	req.Executable = old
	report := r.Preflight(t.Context(), req)
	if !report.Ready || !report.TreeStopped {
		t.Fatalf("replacement preflight: %+v", report)
	}
	req.Prompt = "success"
	result, err := r.Execute(t.Context(), req, nil)
	if err != nil || result.ExitCode != 0 || !result.TreeStopped {
		t.Fatalf("replacement actual fixture: %+v %v", result, err)
	}
}

func TestCodexPackageSelectionAndExplicitScriptDoNotBypassTrust(t *testing.T) {
	root := t.TempDir()
	good := fixtureCodexAppx(t, root, "1.2.3.4", true)
	bad := good
	bad.SignatureKind = "Developer"
	if v := selectCodexPackage([]codexAppxPackage{bad}, ""); v.Path != "" || v.Code != "package_identity_unverified" {
		t.Fatal(v)
	}
	bad = good
	bad.IsDevelopmentMode = true
	if v := selectCodexPackage([]codexAppxPackage{bad}, ""); v.Path != "" {
		t.Fatal(v)
	}
	if v := selectCodexPackage([]codexAppxPackage{good}, "openai.codex_otherpublisher"); v.Path != "" {
		t.Fatal(v)
	}
	absent := fixtureCodexAppx(t, root, "1.1.0.0", false)
	script := filepath.Join(t.TempDir(), "launcher.cmd")
	target := filepath.Join(absent.InstallLocation, codexPackageCLI)
	if err := os.WriteFile(script, []byte("@echo off\r\n\""+target+"\" %*\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r := DefaultRegistry()
	queries := 0
	r.codexAppxQuery = func(context.Context) codexPackageObservation {
		queries++
		return codexPackageObservation{packages: []codexAppxPackage{good}}
	}
	got := r.ResolveLocalExecutableContext(t.Context(), "codex", script, true)
	if got.Path != "" || got.Code != "script_target_unavailable" || queries != 0 || strings.Contains(got.Detail, target) {
		t.Fatal(got, queries)
	}
	other := filepath.Join(t.TempDir(), "codex.exe")
	if err := os.WriteFile(other, []byte("not executed"), 0600); err != nil {
		t.Fatal(err)
	}
	got = r.ResolveLocalExecutableContext(t.Context(), "codex", other, true)
	if got.Path != other || got.Source != "explicit" || queries != 0 {
		t.Fatal(got, queries)
	}
	r.codexAppxQuery = func(context.Context) codexPackageObservation {
		return codexPackageObservation{code: "package_query_failed"}
	}
	got = r.ResolveLocalExecutableContext(t.Context(), "codex", "", true)
	if got.Path != "" || got.Code != "package_query_failed" {
		t.Fatal(got)
	}
}

func TestCodexOrphanedStoreVersionNeverBecomesStandalonePATH(t *testing.T) {
	root := t.TempDir()
	pkg := fixtureCodexAppx(t, root, "2.0.0.0", true)
	old := filepath.Join(pkg.InstallLocation, codexPackageCLI)
	if standaloneCodexPath(old) {
		t.Fatal("orphaned Store binary considered standalone")
	}
	t.Setenv("PATH", filepath.Dir(old))
	t.Setenv("PATHEXT", ".EXE;.CMD")
	r := DefaultRegistry()
	r.codexAppxQuery = func(context.Context) codexPackageObservation { return codexPackageObservation{} }
	got := r.ResolveLocalExecutableContext(t.Context(), "codex", "", true)
	if got.Path != "" || got.Code != "codex_source_unverified" {
		t.Fatalf("stale PATH accepted: %+v", got)
	}
	independent := filepath.Join(root, "standalone", "codex.exe")
	if err := os.MkdirAll(filepath.Dir(independent), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(independent, []byte("fixture only"), 0600); err != nil {
		t.Fatal(err)
	}
	if !standaloneCodexPath(independent) {
		t.Fatal("standalone path not eligible for actual signature verification")
	}
}
