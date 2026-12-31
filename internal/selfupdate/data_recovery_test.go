package selfupdate

import (
	"os"
	"path/filepath"
	"testing"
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
