//go:build windows

package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"coordica/internal/process"
	"golang.org/x/sys/windows"
)

// Native read-only sandbox smoke test before sending private snapshot content
// to a model. It never runs a model or accepts any tool/approval request.
// CLI 0.180's explicit read-only profile includes managed constraints.
// A CLI that cannot prove this sample can be read fails closed.
func probeWindowsLeaderSandbox(ctx context.Context, req Request, mode string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return ErrWindowsLeaderSandbox
	}
	token := make([]byte, 16)
	if _, err = rand.Read(token); err != nil {
		return ErrWindowsLeaderSandbox
	}
	marker := "coordica-sandbox-probe-" + hex.EncodeToString(token)
	f, err := os.CreateTemp(req.WorkDir, "coordica-native-probe-*.txt")
	if err != nil {
		return ErrWindowsLeaderSandbox
	}
	path := f.Name()
	if _, err = f.WriteString(marker); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return ErrWindowsLeaderSandbox
	}
	if err = f.Close(); err != nil {
		_ = os.Remove(path)
		return ErrWindowsLeaderSandbox
	}
	probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	args := []string{"--config", "windows.sandbox=" + codexEffortValue(req.Executable, mode), "sandbox", "-P", ":read-only", "--include-managed-config", "--",
		filepath.Join(system, "cmd.exe"), "/d", "/c", "type", filepath.Base(path)}
	out, _, result, err := process.CollectRaw(probeCtx, process.Spec{Executable: req.Executable, Args: args, Dir: req.WorkDir, Env: executionEnv(req)}, 16<<10, 16<<10)
	if errors.Is(err, process.ErrTreeNotStopped) {
		return errors.Join(ErrWindowsLeaderSandbox, process.ErrTreeNotStopped)
	}
	// No live tree remains on a known pre-start error or verified exit.
	_ = os.Remove(path)
	if err != nil || result.ExitCode != 0 || !result.TreeStopped || strings.TrimSpace(string(out)) != marker {
		return ErrWindowsLeaderSandbox
	}
	return nil
}
