package store

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"coordica/internal/domain"
)

func TestRequirementOriginalReopenAndBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "center.db")
	db := eventStore(t, path)
	const filename = "规划书.md"
	first := []byte("\xef\xbb\xbf验收甲\r\n")
	second := []byte("\xef\xbb\xbf验收乙\r\n")
	if err := db.Update(t.Context(), func(tx *Tx) error {
		if err := tx.InsertRequirementOriginal("project", "one", filename, first); err != nil {
			return err
		}
		return tx.InsertRequirementOriginal("project", "two", filename, second)
	}); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup.db")
	if err := db.Backup(t.Context(), backup); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{path, backup} {
		t.Run(filepath.Base(file), func(t *testing.T) {
			reopened, err := OpenReadOnly(t.Context(), file)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if err := reopened.View(t.Context(), func(tx *Tx) error {
				for id, content := range map[string][]byte{"one": first, "two": second} {
					want := domain.RequirementOriginal{Filename: filename, ContentRevision: 1,
						SizeBytes: int64(len(content)), SHA256: fmt.Sprintf("%x", sha256.Sum256(content))}
					meta, raw, err := tx.RequirementOriginal("project", id)
					if err != nil || meta != want || !bytes.Equal(raw, content) {
						t.Fatalf("%s: metadata or original changed: %+v, %v", id, meta, err)
					}
				}
				if _, raw, err := tx.RequirementOriginal("other", "one"); !errors.Is(err, domain.ErrNotFound) || raw != nil {
					t.Fatalf("wrong project returned data: %v", err)
				}
				if _, err := tx.RequirementOriginalMetadata("project", "absent"); !errors.Is(err, domain.ErrNotFound) {
					t.Fatalf("missing requirement metadata: %v", err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRequirementOriginalInsertFailureRollsBackCreation(t *testing.T) {
	db := eventStore(t, filepath.Join(t.TempDir(), "center.db"))
	err := db.Update(t.Context(), func(tx *Tx) error {
		if err := tx.Put("requirement", "req", domain.Requirement{ID: "req"}); err != nil {
			t.Fatal(err)
		}
		if err := tx.Audit(domain.Event{Kind: "requirement.created", ObjectID: "req"}); err != nil {
			t.Fatal(err)
		}
		if err := tx.InsertRequirementOriginal("project", "req", "plan.txt", []byte("first")); err != nil {
			t.Fatal(err)
		}
		return tx.InsertRequirementOriginal("project", "req", "plan.txt", []byte("other"))
	})
	if err == nil {
		t.Fatal("duplicate insert replaced the original")
	}
	for _, table := range []string{"requirement_original", "records", "audit", "outbox"} {
		var count int
		if err := db.db.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("%s survived rollback: %d, %v", table, count, err)
		}
	}
}

func TestRequirementOriginalRejectsMismatchedBytes(t *testing.T) {
	db := eventStore(t, filepath.Join(t.TempDir(), "center.db"))
	if err := db.Update(t.Context(), func(tx *Tx) error {
		if err := tx.InsertRequirementOriginal("project", "req", "plan.txt", []byte("first")); err != nil {
			return err
		}
		_, err := tx.tx.ExecContext(tx.ctx, "UPDATE requirement_original SET content = ?", []byte("other"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.View(t.Context(), func(tx *Tx) error {
		if _, raw, err := tx.RequirementOriginal("project", "req"); err == nil || errors.Is(err, domain.ErrNotFound) || raw != nil {
			t.Fatalf("mismatched bytes must fail closed: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
