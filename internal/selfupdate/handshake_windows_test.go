//go:build windows

package selfupdate

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"coordica/internal/filelock"
	"golang.org/x/sys/windows"
)

func TestConsoleReadinessDuringSharingViolation(t *testing.T) {
	for _, name := range []string{"started.json", "active.json"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			r := childReceipt{Nonce: strings.Repeat("a", 64), PID: os.Getpid(), Build: CurrentBuild()}
			var handshake func(context.Context) error
			if name == "started.json" {
				r.Build.Clean = true
				m := managedProcess{dir: dir, nonce: r.Nonce, build: r.Build,
					cmd: &exec.Cmd{Process: &os.Process{Pid: r.PID}}, done: make(chan struct{})}
				handshake = func(ctx context.Context) error {
					return m.awaitHandshake(ctx, "started.json", "active.json")
				}
			} else {
				child := SupervisedChild{dir: dir, nonce: r.Nonce}
				handshake = child.Started
			}

			mustFixture(t, writeControl(dir, name, r))
			unlock, err := filelock.Acquire(filepath.Join(dir, name))
			mustFixture(t, err)
			defer unlock()
			if err := readControl(dir, name, new(childReceipt)); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
				t.Fatalf("expected exclusive handle to deny reading, got %v", err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
			defer cancel()
			if err := handshake(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("locked receipt must wait until cancellation: %v", err)
			}
			if name == "started.json" {
				if _, err := os.Stat(filepath.Join(dir, "active.json")); !os.IsNotExist(err) {
					t.Fatal("granted a permit without reading the receipt")
				}
			}
			timer := time.AfterFunc(120*time.Millisecond, unlock)
			defer timer.Stop()
			mustFixture(t, handshake(t.Context()))
			r.Nonce = strings.Repeat("b", 64)
			mustFixture(t, writeControl(dir, name, r))
			if err := handshake(t.Context()); err == nil {
				t.Fatal("accepted another generation's receipt")
			}
		})
	}
	if waitingForReceipt(os.ErrPermission) || waitingForReceipt(windows.ERROR_ACCESS_DENIED) {
		t.Fatal("access denied must still fail immediately")
	}
}
