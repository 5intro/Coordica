package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/localfile"
)

type scopeLocalEntry struct {
	Path, Status, SHA256, Mode, BaseOID string
	Size                                int64
}
type scopeLocalRecord struct {
	Version                      int
	NodeID                       string
	TaskID                       string
	AuthorizationVersion         int64
	AllowedPaths, ProtectedPaths []string
	Receipt                      domain.ScopePreservationReceipt
	Entries                      []scopeLocalEntry
}

func scopePreservationDir(dataDir, runID string) string {
	return filepath.Join(dataDir, "scope-preservation", runName(runID))
}
func scopeDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
func scopeRecordDigest(record scopeLocalRecord) (string, error) {
	record.Receipt.ManifestSHA256 = ""
	data, err := json.Marshal(record)
	if err != nil {
		return "", err
	}
	return scopeDigest(data), nil
}
func scopeManagedWorkdir(dataDir, workdir string) bool {
	root, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		return false
	}
	work, err := filepath.EvalSymlinks(workdir)
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(root, work)
	return err == nil && relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// preserveScope stores only actual ordinary authorized working changes in a
// private content-addressed journal separate from the workspace. No commit,
// Git candidate or authorization is produced. The original workspace/index
// and any omitted bytes remain untouched.
func (r *Runner) preserveScope(ctx context.Context, record spool) (*domain.ScopePreservationReceipt, error) {
	a := record.Assignment
	if a.Run.ID == "" || a.Run.NodeID != r.config.NodeID || !scopeManagedWorkdir(r.config.DataDir, record.WorkDir) {
		return nil, errors.New("scope preservation requires original managed Runner workspace")
	}
	dir := scopePreservationDir(r.config.DataDir, a.Run.ID)
	if err := safeScopePreservationDir(r.config.DataDir, dir); err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(dir, "manifest.json")); err == nil {
		previous, err := loadScopeRecord(dir)
		if err != nil {
			return nil, err
		}
		if previous.NodeID != a.Run.NodeID || previous.TaskID != a.Task.ID || previous.AuthorizationVersion != a.Run.AuthorizationVersion || domain.ValidateScopePreservation(&previous.Receipt, a.Run) != nil ||
			!reflect.DeepEqual(previous.AllowedPaths, a.Task.AllowedPaths) || !reflect.DeepEqual(previous.ProtectedPaths, a.Project.ProtectedPaths) {
			return nil, errors.New("preserved original scope identity changed")
		}
		return &previous.Receipt, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	captured, err := r.git.CaptureScopeChanges(ctx, record.WorkDir, gitops.OID(a.Run.Base), a.Task.AllowedPaths, a.Project.ProtectedPaths)
	if err != nil {
		return nil, err
	}
	local := scopeLocalRecord{Version: 1, NodeID: a.Run.NodeID, TaskID: a.Task.ID, AuthorizationVersion: a.Run.AuthorizationVersion,
		AllowedPaths: a.Task.AllowedPaths, ProtectedPaths: a.Project.ProtectedPaths,
		Receipt: domain.ScopePreservationReceipt{RunID: a.Run.ID, Generation: a.Run.Generation, Base: a.Run.Base, State: "clean", Changes: []domain.ScopePreservedChange{}, OmittedCount: captured.OmittedCount},
		Entries: []scopeLocalEntry{}}
	for _, ch := range a.Run.CheckResults {
		ch.Output = ""
		local.Receipt.ExistingChecks = append(local.Receipt.ExistingChecks, ch)
	}
	if len(captured.Changes) > 0 {
		local.Receipt.State = "preserved"
	}
	if captured.OmittedCount > 0 {
		local.Receipt.State = "partial"
	}
	if err = localfile.MkdirAllDurable(dir, 0700); err != nil {
		return nil, err
	}
	if err = localfile.Protect(dir); err != nil {
		return nil, err
	}
	for _, change := range captured.Changes {
		entry := scopeLocalEntry{change.Path, change.Status, change.SHA256, change.Mode, change.BaseOID, change.Size}
		local.Entries = append(local.Entries, entry)
		local.Receipt.Changes = append(local.Receipt.Changes, domain.ScopePreservedChange{Path: change.Path, Status: change.Status, SHA256: change.SHA256, Size: change.Size})
		if change.Status == "deleted" {
			continue
		}
		if scopeDigest(change.Data) != change.SHA256 {
			return nil, errors.New("scope capture content mismatch")
		}
		file := filepath.Join(dir, change.SHA256+".blob")
		if _, err = os.Lstat(file); err == nil {
			previous, readErr := readScopeBlob(file, entry)
			if readErr != nil || !reflect.DeepEqual(previous, change.Data) {
				return nil, errors.New("existing scope blob differs")
			}
		} else if errors.Is(err, os.ErrNotExist) {
			if err = localfile.WritePrivate(file, change.Data); err != nil {
				return nil, err
			}
		} else {
			return nil, err
		}
	}
	local.Receipt.ManifestSHA256, err = scopeRecordDigest(local)
	if err != nil {
		return nil, err
	}
	if err = domain.ValidateScopePreservation(&local.Receipt, a.Run); err != nil {
		return nil, err
	}
	if err = writePrivateJSON(filepath.Join(dir, "manifest.json"), local); err != nil {
		return nil, err
	}
	return &local.Receipt, nil
}

func readScopeBlob(file string, e scopeLocalEntry) ([]byte, error) {
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() != e.Size || e.Size < 0 || e.Size > 2<<20 {
		return nil, errors.New("preserved scope blob missing or invalid")
	}
	if err = localfile.CheckPrivate(file); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(file)
	if err != nil || int64(len(b)) != e.Size || scopeDigest(b) != e.SHA256 {
		return nil, errors.New("preserved scope blob checksum mismatch")
	}
	return b, nil
}

func loadScopeRecord(dir string) (scopeLocalRecord, error) {
	var record scopeLocalRecord
	path := filepath.Join(dir, "manifest.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return record, errors.New("scope manifest missing or invalid")
	}
	if err = localfile.CheckPrivate(path); err != nil {
		return record, err
	}
	if err = readJSON(path, &record); err != nil {
		return record, err
	}
	digest, err := scopeRecordDigest(record)
	if err != nil || record.Version != 1 || digest != record.Receipt.ManifestSHA256 || len(record.Entries) != len(record.Receipt.Changes) {
		return record, errors.New("scope manifest checksum mismatch")
	}
	for i, e := range record.Entries {
		ch := record.Receipt.Changes[i]
		if e.Path != ch.Path || e.Status != ch.Status || e.SHA256 != ch.SHA256 || e.Size != ch.Size || gitops.ValidatePath(e.Path) != nil || gitops.ScopeSensitivePath(e.Path) {
			return record, errors.New("scope manifest path evidence mismatch")
		}
		if e.Status != "deleted" {
			if _, decodeErr := hex.DecodeString(e.SHA256); len(e.SHA256) != 64 || e.SHA256 != strings.ToLower(e.SHA256) || decodeErr != nil {
				return record, errors.New("invalid scope blob name")
			}
			if _, err = readScopeBlob(filepath.Join(dir, e.SHA256+".blob"), e); err != nil {
				return record, err
			}
		}
	}
	return record, nil
}

func (r *Runner) verifyScopePreservation(ctx context.Context, record spool, receipt *domain.ScopePreservationReceipt) error {
	if receipt == nil {
		return errors.New("scope preservation receipt missing")
	}
	dir := scopePreservationDir(r.config.DataDir, record.Assignment.Run.ID)
	if err := safeScopePreservationDir(r.config.DataDir, dir); err != nil {
		return err
	}
	local, err := loadScopeRecord(dir)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(local.Receipt, *receipt) || local.NodeID != record.Assignment.Run.NodeID || local.TaskID != record.Assignment.Task.ID || local.AuthorizationVersion != record.Assignment.Run.AuthorizationVersion ||
		domain.ValidateScopePreservation(receipt, record.Assignment.Run) != nil {
		return errors.New("scope preservation no longer matches original Run")
	}
	if !scopeManagedWorkdir(r.config.DataDir, record.WorkDir) || !reflect.DeepEqual(local.AllowedPaths, record.Assignment.Task.AllowedPaths) ||
		!reflect.DeepEqual(local.ProtectedPaths, record.Assignment.Project.ProtectedPaths) {
		return errors.New("scope preservation no longer matches original workspace or authorization")
	}
	return r.verifyScopeWorktree(ctx, record.Assignment, record.WorkDir, local)
}

// The immutable journal must still describe the actual stopped workspace on
// receipt replay, and the newly restored workspace before starting the tool.
func (r *Runner) verifyScopeWorktree(ctx context.Context, a domain.Assignment, workdir string, local scopeLocalRecord) error {
	actual, err := r.git.CaptureScopeChanges(ctx, workdir, gitops.OID(a.Run.Base), a.Task.AllowedPaths, a.Project.ProtectedPaths)
	if err != nil || actual.OmittedCount != 0 || len(actual.Changes) != len(local.Entries) {
		return scopeSafeFailure("scope workspace could not be verified", err)
	}
	for i, ch := range actual.Changes {
		e := local.Entries[i]
		if ch.Path != e.Path || ch.Status != e.Status || ch.SHA256 != e.SHA256 || ch.Size != e.Size || ch.Mode != e.Mode || ch.BaseOID != e.BaseOID {
			return errors.New("scope workspace does not match preserved manifest")
		}
	}
	return nil
}
