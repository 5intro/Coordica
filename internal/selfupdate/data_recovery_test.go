package selfupdate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/localfile"
)

func TestRecoverStoppedDataPreservesFailedDataAndOriginalSnapshot(t *testing.T) {
	parent := t.TempDir()
	data := filepath.Join(parent, "data")
	if err := os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(data, "ledger")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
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
	if err = os.WriteFile(path, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	failed, err := recoverStoppedData(t.Context(), data, backup, digest)
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{path: "old", filepath.Join(failed, "ledger"): "new", filepath.Join(backup, "data", "ledger"): "old"} {
		got, err := os.ReadFile(p)
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q %v", p, got, err)
		}
	}
}

func TestRecoverStoppedDataRejectsCorruptedSnapshotBeforeChangingData(t *testing.T) {
	parent := t.TempDir()
	data := filepath.Join(parent, "data")
	if err := os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(data, "ledger")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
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
	if err = os.WriteFile(path, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(backup, "data", "ledger"), []byte("BAD"), 0600); err != nil {
		t.Fatal(err)
	}
	if failed, err := recoverStoppedData(t.Context(), data, backup, digest); err == nil || failed != "" {
		t.Fatalf("corrupted snapshot accepted %s %v", failed, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "new" {
		t.Fatalf("active data changed %q %v", got, err)
	}
}

func TestRecoveryPrivateIdentityAcrossLongUnicodePaths(t *testing.T) {
	data := filepath.Join(t.TempDir(), "配对 节点")
	rel := filepath.Join(strings.Repeat("升级 与恢复 long directory 0123456789/", 9), "注册 信息.json")
	path := filepath.Join(data, rel)
	if err := localfile.WritePrivate(path, []byte("original")); err != nil {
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
	if err := localfile.WritePrivate(path, []byte("failed")); err != nil {
		t.Fatal(err)
	}
	failed, err := recoverStoppedData(t.Context(), data, backup, digest)
	if err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{
		path: "original", filepath.Join(backup, "data", rel): "original", filepath.Join(failed, rel): "failed",
	} {
		if err := localfile.CheckPrivate(file); err != nil {
			t.Fatal("missing private file protections", err)
		}
		raw, err := os.ReadFile(file)
		if err != nil || string(raw) != want {
			t.Fatalf("identity mismatch after recovery at %s: %v", file, err)
		}
	}
}
