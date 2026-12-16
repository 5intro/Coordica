package store

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"

	"coordica/internal/domain"
)

// Keep the original bytes out of requirement records and snapshots, but in
// the same SQLite transaction and backup as the first content revision.
func initializeRequirementOriginals(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS requirement_original(
 project_id TEXT NOT NULL CHECK(project_id <> ''), requirement_id TEXT NOT NULL CHECK(requirement_id <> ''),
 filename TEXT NOT NULL CHECK(filename <> ''), content_revision INTEGER NOT NULL CHECK(content_revision = 1),
 sha256 TEXT NOT NULL CHECK(length(sha256) = 64), content BLOB NOT NULL CHECK(typeof(content) = 'blob'),
 size_bytes INTEGER NOT NULL CHECK(size_bytes > 0 AND size_bytes = length(content)),
 PRIMARY KEY(project_id, requirement_id))`)
	return err
}

func originalDigest(content []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(content))
}

// Insert only. A retry replays the application receipt, never replaces a file.
func (t *Tx) InsertRequirementOriginal(projectID, requirementID, filename string, content []byte) error {
	if len(content) > domain.MaxRequirementOriginalBytes {
		return errors.New("requirement original too large")
	}
	_, err := t.tx.ExecContext(t.ctx, `INSERT INTO requirement_original
 (project_id, requirement_id, filename, content_revision, sha256, content, size_bytes)
 VALUES(?, ?, ?, 1, ?, ?, ?)`, projectID, requirementID, filename, originalDigest(content), content, len(content))
	return err
}

func (t *Tx) RequirementOriginalMetadata(projectID, requirementID string) (domain.RequirementOriginal, error) {
	var meta domain.RequirementOriginal
	err := t.tx.QueryRowContext(t.ctx, `SELECT filename, content_revision, sha256, size_bytes
 FROM requirement_original WHERE project_id = ? AND requirement_id = ?`, projectID, requirementID).
		Scan(&meta.Filename, &meta.ContentRevision, &meta.SHA256, &meta.SizeBytes)
	if errors.Is(err, sql.ErrNoRows) {
		err = domain.ErrNotFound
	}
	return meta, err
}

func (t *Tx) RequirementOriginal(projectID, requirementID string) (domain.RequirementOriginal, []byte, error) {
	meta, err := t.RequirementOriginalMetadata(projectID, requirementID)
	if err != nil {
		return domain.RequirementOriginal{}, nil, err
	}
	if meta.SizeBytes <= 0 || meta.SizeBytes > domain.MaxRequirementOriginalBytes {
		return domain.RequirementOriginal{}, nil, errors.New("invalid requirement original size")
	}
	var content []byte
	err = t.tx.QueryRowContext(t.ctx, `SELECT content FROM requirement_original
 WHERE project_id = ? AND requirement_id = ?`, projectID, requirementID).Scan(&content)
	if err != nil {
		return domain.RequirementOriginal{}, nil, err
	}
	if int64(len(content)) != meta.SizeBytes || originalDigest(content) != meta.SHA256 {
		return domain.RequirementOriginal{}, nil, errors.New("requirement original integrity check failed")
	}
	return meta, content, nil
}
