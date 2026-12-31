//go:build windows

package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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
	req := fixtureRequest(t, "codex", "args")
	req.WorkDir = filepath.Join(t.TempDir(), "中文 Project With Spaces")
	for len(req.WorkDir) < 180 {
		req.WorkDir = filepath.Join(req.WorkDir, "nested workspace path")
	}
	if err := os.MkdirAll(req.WorkDir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"elevated", "unelevated"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv(windowsLeaderSandboxEnv, mode)
			req.Role = "leader"
			req.Model = "fixture-choice"
			req.ReasoningEffort = "high"
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			result, err := Execute(ctx, req, nil)
			if err != nil || !result.TreeStopped || result.ExitCode != 0 {
				t.Fatal(result, err)
			}
			var args []string
			if err := json.Unmarshal([]byte(result.OutputText), &args); err != nil {
				t.Fatal(err)
			}
			for _, expected := range []string{"read-only", "never", "fixture-choice", "windows.sandbox=" + codexEffortValue(req.Executable, mode), "model_reasoning_effort=" + codexEffortValue(req.Executable, "high")} {
				if !slices.Contains(args, expected) {
					t.Fatalf("missing argument %s in %q", expected, args)
				}
			}
		})
	}
}
