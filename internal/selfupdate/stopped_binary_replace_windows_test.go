//go:build windows

package selfupdate

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"coordica/internal/localfile"
	"golang.org/x/sys/windows"
)

func TestWindowsStoppedBinaryRetryAfterTransientShareRelease(t *testing.T) {
	dir := t.TempDir()
	source, target := filepath.Join(dir, "new.exe"), filepath.Join(dir, "程序.exe")
	for path, body := range map[string]string{source: "new", target: "old"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = windows.CloseHandle(h)
		}
	}()
	attempts := 0
	err = retryStoppedBinaryMove(source, target, digestOf("new"), digestOf("old"), 3, 3, func(from, to string) error {
		attempts++
		err := localfile.Replace(from, to)
		if attempts == 1 {
			if !retryableStoppedBinaryMove(err) {
				t.Fatalf("actual share lock didn't return temporary denial: %v", err)
			}
			if closeErr := windows.CloseHandle(h); closeErr != nil {
				t.Fatal(closeErr)
			}
			closed = true
		}
		return err
	}, retryableStoppedBinaryMove, time.Second, 10*time.Millisecond)
	if err != nil || attempts < 2 || checkDigest(target, digestOf("new"), 3) != nil {
		t.Fatalf("released share did not permit verified retry: attempts=%d %v", attempts, err)
	}
}
