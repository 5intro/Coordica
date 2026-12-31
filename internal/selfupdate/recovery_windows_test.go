//go:build windows

package selfupdate

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/localfile"
	"golang.org/x/sys/windows"
)

func TestWindowsUpdatePreservesLockedExecutable(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "本机 程序.exe")
	candidate := filepath.Join(root, "new.verified")
	for path, value := range map[string]string{target: "old", candidate: "new"} {
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Allow the updater to read and back up the executable, but withhold
	// FILE_SHARE_DELETE just as a process holding the installed image can.
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	a := Artifact{Size: 3, SHA256: digestOf("new")}
	result, err := replaceStopped(target, candidate, digestOf("old"), a, func() (bool, error) {
		t.Fatal("started a candidate after a failed replacement")
		return false, nil
	})
	if err == nil || !strings.Contains(err.Error(), "replace stopped binary") || result.State != "" {
		t.Fatalf("replacement was not blocked by the open handle: %+v %v", result, err)
	}
	for _, path := range []string{target, result.Backup} {
		if err := checkDigest(path, digestOf("old"), 3); err != nil {
			t.Fatalf("original bytes lost: %v", err)
		}
	}
}

func TestWindowsRecoveryRejectsChangedPrivateACL(t *testing.T) {
	data := filepath.Join(t.TempDir(), "测试 节点")
	path := filepath.Join(data, "runner.json")
	if err := localfile.WritePrivate(path, []byte("before")); err != nil {
		t.Fatal(err)
	}
	backup, err := backupStoppedData(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	_, digest, err := readBackupManifest(backup)
	if err != nil {
		t.Fatal(err)
	}
	if err := localfile.WritePrivate(path, []byte("after")); err != nil {
		t.Fatal(err)
	}
	// Same bytes, inherited permissions only. Change just the private test
	// copy, keeping its protected parent and the active identity untouched.
	copyPath := filepath.Join(backup, "data", "runner.json")
	if err := localfile.CheckPrivate(copyPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(copyPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyPath, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	if localfile.CheckPrivate(copyPath) == nil {
		t.Fatal("fixture did not lose DACL protection")
	}
	if failed, err := recoverStoppedData(t.Context(), data, backup, digest); err == nil || failed != "" || !strings.Contains(err.Error(), "permission changed") {
		t.Fatalf("accepted a changed private backup ACL: %q %v", failed, err)
	}
	if localfile.CheckPrivate(path) != nil || checkDigest(path, digestOf("after"), 5) != nil {
		t.Fatal("changed live data during failed recovery")
	}
}

func TestWindowsDedicatedDataOnAnotherDrive(t *testing.T) {
	// Validate the launch paths without opening either drive.
	for _, role := range []string{"serve", "runner"} {
		data := `D:\Coordica\专用 数据`
		err := validateSupervisorConfig(SupervisorConfig{
			Target: `C:\Coordica\coordica.exe`, Data: data, APIVersion: "v1",
			Args: []string{role, "--data", data}, Key: make(ed25519.PublicKey, ed25519.PublicKeySize),
		})
		if err != nil {
			t.Fatalf("dedicated cross-drive data rejected: %v", err)
		}
	}
}
