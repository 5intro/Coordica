//go:build windows

package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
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
