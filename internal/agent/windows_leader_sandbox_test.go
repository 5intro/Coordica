package agent

import (
	"runtime"
	"slices"
	"testing"
)

func TestWindowsLeaderSandboxConfiguration(t *testing.T) {
	def, _ := DefaultRegistry().Resolve("codex")
	for _, mode := range []string{"elevated", "unelevated"} {
		t.Setenv(windowsLeaderSandboxEnv, mode)
		v, err := validateWindowsLeaderSandbox()
		if err != nil || v != mode {
			t.Fatal(v, err)
		}
		args := launchArgs(def, Request{Role: "leader", Executable: "codex.exe"})
		if (runtime.GOOS == "windows") != slices.Contains(args, "windows.sandbox="+codexEffortValue("codex.exe", mode)) {
			t.Fatal(args)
		}
		if !slices.Contains(args, "read-only") || !slices.Contains(args, "never") || !slices.Contains(args, "--ignore-user-config") {
			t.Fatal(args)
		}
	}
	t.Setenv(windowsLeaderSandboxEnv, "danger-full-access")
	if _, err := validateWindowsLeaderSandbox(); err == nil {
		t.Fatal("invalid sandbox accepted")
	}
}
