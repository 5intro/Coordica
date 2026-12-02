package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenReadOnlyReadsExistingStoreAndRejectsWrites(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	seed := filepath.Join(dir, "seed.db")
	writer, err := Open(seed)
	if err != nil {
		t.Fatal(err)
	}
	const original = "saved value"
	writeErr := writer.Update(ctx, func(tx *Tx) error {
		return tx.Put("fixture", "record", original)
	})
	if err := errors.Join(writeErr, writer.Close()); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, "existing # 100%.db")
	if err := os.Rename(seed, path); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := OpenReadOnly(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	var saved string
	readErr := reader.View(ctx, func(tx *Tx) error {
		return tx.Get("fixture", "record", &saved)
	})
	updateErr := reader.Update(ctx, func(tx *Tx) error {
		return tx.Put("fixture", "record", "changed value")
	})
	if err := errors.Join(readErr, reader.Close()); err != nil {
		t.Fatal(err)
	}
	if saved != original {
		t.Fatalf("record = %q, want %q", saved, original)
	}
	if updateErr == nil {
		t.Fatal("read-only store accepted an update")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("reading or attempting an update changed the database bytes")
	}
}

func TestOpenReadOnlyDoesNotCreateMissingPaths(t *testing.T) {
	dir := t.TempDir()
	missingFile := filepath.Join(dir, "missing.db")
	missingDir := filepath.Join(dir, "missing-directory")
	for _, tc := range []struct {
		name, path, absent string
	}{
		{name: "missing file", path: missingFile, absent: missingFile},
		{name: "missing directory", path: filepath.Join(missingDir, "missing.db"), absent: missingDir},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if db, err := OpenReadOnly(t.Context(), tc.path); err == nil {
				db.Close()
				t.Fatal("read-only open accepted a missing database")
			}
			if _, err := os.Lstat(tc.absent); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected %q to remain absent, got %v", tc.absent, err)
			}
		})
	}
}
