package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/process"
)

// restoreScopePreservation is only called with an authenticated, explicitly
// authorized continuation assignment. It cannot revive the old lease, change
// base, move to another node, or restore a partially captured workspace.
func (r *Runner) restoreScopePreservation(ctx context.Context, a domain.Assignment, c *domain.ScopeContinuation, workdir string) error {
	if c == nil {
		return nil
	}
	if c.Preservation == nil || c.ScopeID == "" || c.OriginalRunID == "" || c.OriginalRunID == a.Run.ID || c.OriginalGeneration >= a.Run.Generation ||
		c.NodeID != r.config.NodeID || c.NodeID != a.Run.NodeID || c.Base != a.Run.Base || c.AuthorizationVersion != a.Run.AuthorizationVersion ||
		c.AuthorizationVersion != a.Task.AuthorizationVersion || c.OriginalAuthorizationVersion > c.AuthorizationVersion ||
		c.Preservation.RunID != c.OriginalRunID || c.Preservation.Generation != c.OriginalGeneration || c.Preservation.Base != c.Base ||
		c.Preservation.ManifestSHA256 != c.ManifestSHA256 || c.Preservation.OmittedCount != 0 ||
		c.Preservation.State != "clean" && c.Preservation.State != "preserved" || !scopeManagedWorkdir(r.config.DataDir, workdir) {
		return errors.New("scope continuation does not match original node, base or authorization")
	}
	dir := scopePreservationDir(r.config.DataDir, c.OriginalRunID)
	if err := safeScopePreservationDir(r.config.DataDir, dir); err != nil {
		return err
	}
	local, err := loadScopeRecord(dir)
	if err != nil {
		return err
	}
	if local.NodeID != c.NodeID || local.TaskID != a.Task.ID || local.AuthorizationVersion != c.OriginalAuthorizationVersion || !reflect.DeepEqual(local.Receipt, *c.Preservation) {
		return errors.New("scope continuation local snapshot mismatch")
	}
	// An explicit denied request may resume unchanged original scope without
	// expanding authorization. Equal versions are safe only with identical paths.
	if c.OriginalAuthorizationVersion == c.AuthorizationVersion && !reflect.DeepEqual(a.Task.AllowedPaths, local.AllowedPaths) {
		return errors.New("unchanged authorization cannot expand scope")
	}
	oldScope, err := gitops.NewScope(local.AllowedPaths, local.ProtectedPaths)
	if err != nil {
		return err
	}
	newScope, err := gitops.NewScope(a.Task.AllowedPaths, a.Project.ProtectedPaths)
	if err != nil {
		return err
	}
	if err = r.git.VerifyClean(ctx, workdir, gitops.OID(c.Base)); err != nil {
		return scopeSafeFailure("scope continuation destination not clean at exact base", err)
	}
	// Prevalidate every entry and blob before writing any file.
	contents := make(map[string][]byte)
	var total int64
	for _, e := range local.Entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		prior, current := oldScope.Check([]string{e.Path}), newScope.Check([]string{e.Path})
		if !prior.Allowed || !current.Allowed || len(prior.Protected) > 0 || len(current.Protected) > 0 || gitops.ScopeSensitivePath(e.Path) {
			return errors.New("scope continuation entry outside old/new authorization")
		}
		if e.Status == "deleted" {
			continue
		}
		if e.Mode != "100644" && e.Mode != "100755" {
			return errors.New("scope continuation file mode invalid")
		}
		b, err := readScopeBlob(filepath.Join(dir, e.SHA256+".blob"), e)
		if err != nil {
			return err
		}
		total += int64(len(b))
		if total > 64<<20 {
			return errors.New("scope continuation exceeds bound")
		}
		contents[e.Path] = b
	}
	fs, err := os.OpenRoot(workdir)
	if err != nil {
		return err
	}
	defer fs.Close()
	targets := make(map[string]os.FileInfo)
	for _, e := range local.Entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := filepath.FromSlash(e.Path)
		// Reject any existing link or nonordinary parent in the clean destination.
		p := filepath.Dir(name)
		for p != "." {
			info, err := fs.Lstat(p)
			if err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
				return errors.New("scope continuation parent not ordinary")
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			p = filepath.Dir(p)
		}
		info, statErr := fs.Lstat(name)
		switch e.Status {
		case "added":
			if !errors.Is(statErr, os.ErrNotExist) {
				return errors.New("new scope continuation file already exists")
			}
		case "modified", "deleted":
			if statErr != nil || !info.Mode().IsRegular() {
				return errors.New("original scope continuation file missing")
			}
			f, err := fs.Open(name)
			if err != nil {
				return err
			}
			err = gitops.VerifyScopeFile(f, info)
			f.Close()
			if err != nil {
				return err
			}
			targets[name] = info
		default:
			return errors.New("scope continuation change status invalid")
		}
	}
	for _, e := range local.Entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := filepath.FromSlash(e.Path)
		if e.Status == "deleted" {
			if err = fs.Remove(name); err != nil {
				return err
			}
			continue
		}
		if err = fs.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		mode := os.FileMode(0600)
		if e.Mode == "100755" {
			mode = 0700
		}
		flags := os.O_WRONLY
		if e.Status == "added" {
			flags = os.O_WRONLY | os.O_CREATE | os.O_EXCL
		}
		f, err := fs.OpenFile(name, flags, mode)
		if err != nil {
			return err
		}
		// A clean Git diff cannot distinguish a hard link. Recheck the
		// actual write handle before truncating the original file.
		if e.Status == "modified" {
			if err = gitops.VerifyScopeFile(f, targets[name]); err == nil {
				err = f.Truncate(0)
			}
		}
		if err == nil {
			_, err = f.Write(contents[e.Path])
		}
		if err == nil {
			err = f.Chmod(mode)
		}
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
	}
	// Verify actual restored bytes, modes, deletions, base and absence of any
	// additional changed path. A failed restore never falls through to agent run.
	actual, err := r.git.CaptureScopeChanges(ctx, workdir, gitops.OID(c.Base), a.Task.AllowedPaths, a.Project.ProtectedPaths)
	if err != nil || actual.OmittedCount != 0 || len(actual.Changes) != len(local.Entries) {
		return scopeSafeFailure("scope continuation restored state could not be verified", err)
	}
	for i, ch := range actual.Changes {
		e := local.Entries[i]
		if ch.Path != e.Path || ch.Status != e.Status || ch.SHA256 != e.SHA256 || ch.Size != e.Size || ch.Mode != e.Mode || ch.BaseOID != e.BaseOID {
			return errors.New("scope continuation restored content does not match manifest")
		}
	}
	return nil
}

func safeScopePreservationDir(dataDir, dir string) error {
	rel, err := filepath.Rel(dataDir, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("scope preservation directory outside Runner data")
	}
	fs, err := os.OpenRoot(dataDir)
	if err != nil {
		return err
	}
	defer fs.Close()
	for _, p := range []string{filepath.Dir(rel), rel} {
		info, err := fs.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("scope preservation directory not ordinary")
		}
	}
	return nil
}

// Preserve tree-stop uncertainty without exposing raw filesystem diagnostics.
func scopeSafeFailure(message string, err error) error {
	if errors.Is(err, process.ErrTreeNotStopped) {
		return errors.Join(errors.New(message), process.ErrTreeNotStopped, gitops.ErrGit)
	}
	return errors.New(message)
}
