package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"coordica/internal/localfile"
)

const maxBackupManifest = 16 << 20

func readBackupManifest(path string) ([]byte, string, error) {
	f, err := openRegular(filepath.Join(path, "manifest.json"))
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxBackupManifest+1))
	if err != nil || len(raw) > maxBackupManifest {
		return nil, "", errors.New("invalid backup manifest size")
	}
	hash := sha256.Sum256(raw)
	return raw, hex.EncodeToString(hash[:]), nil
}

// recoverStoppedData restores the exact captured file bytes only when the
// caller holds exclusive installation ownership and all processes using the
// directory are confirmed stopped. It preserves the failed new data and the
// original recovery snapshot. The manifest identity must come from the
// trusted pre-activation receipt, not from the browser or a fresh manifest.
func recoverStoppedData(ctx context.Context, data, backup, manifestSHA string) (string, error) {
	if !filepath.IsAbs(data) || !filepath.IsAbs(backup) || data == backup ||
		filepath.Dir(data) != filepath.Dir(backup) || !digestRE.MatchString(manifestSHA) {
		return "", errors.New("invalid data recovery identity")
	}
	raw, digest, err := readBackupManifest(backup)
	if err != nil || digest != manifestSHA {
		return "", errors.New("recovery manifest changed")
	}
	var m dataBackupManifest
	if strict(raw, &m) != nil || m.Version != 1 || len(m.Entries) == 0 || len(m.Entries) > maxBackupEntries {
		return "", errors.New("invalid recovery manifest")
	}
	if info, e := os.Lstat(data); e != nil || !info.IsDir() {
		return "", errors.New("active data directory is unavailable")
	}
	// A separate sibling receives a fully verified reconstruction before
	// either of the two directory renames. No partial restore touches data.
	stage, err := os.MkdirTemp(filepath.Dir(data), ".coordica-restore-data-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	if err = localfile.Protect(stage); err != nil {
		return "", err
	}
	fresh := filepath.Join(stage, "restore")
	if err = os.Mkdir(fresh, 0700); err != nil {
		return "", err
	}
	if err = reconstructBackup(ctx, backup, fresh, m); err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	// Keep failed state under a separately protected parent that is never
	// removed here. Its exact location is returned even on a failed rename.
	holding, err := os.MkdirTemp(filepath.Dir(data), ".coordica-failed-data-*")
	if err != nil {
		return "", err
	}
	if err = localfile.Protect(holding); err != nil {
		_ = os.Remove(holding)
		return "", err
	}
	failed := filepath.Join(holding, "data")
	if err = os.Rename(data, failed); err != nil {
		_ = os.Remove(holding)
		return "", fmt.Errorf("cannot preserve failed data: %w", err)
	}
	if err = os.Rename(fresh, data); err != nil {
		if undo := os.Rename(failed, data); undo != nil {
			return failed, errors.Join(err, fmt.Errorf("cannot restore active directory name: %w", undo))
		}
		_ = os.Remove(holding)
		return "", err
	}
	return failed, nil
}

func reconstructBackup(ctx context.Context, backup, fresh string, m dataBackupManifest) error {
	directories := map[string]bool{}
	seen := map[string]bool{}
	var total int64
	for _, e := range m.Entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		rel := filepath.FromSlash(e.Path)
		if !filepath.IsLocal(rel) || filepath.ToSlash(filepath.Clean(rel)) != e.Path ||
			seen[strings.ToLower(e.Path)] || (rel != "." && !directories[filepath.Dir(rel)]) {
			return errors.New("invalid or duplicate recovery entry")
		}
		seen[strings.ToLower(e.Path)] = true
		to, from := filepath.Join(fresh, rel), filepath.Join(backup, "data", rel)
		info, err := os.Lstat(from)
		if err != nil {
			return err
		}
		switch {
		case e.Mode.IsDir():
			if !info.IsDir() || e.SHA256 != "" || e.Size != 0 || e.Private {
				return errors.New("recovery directory changed")
			}
			if rel != "." {
				if err = os.Mkdir(to, 0700); err != nil {
					return err
				}
			}
			directories[rel] = true
		case e.Mode.IsRegular():
			if !info.Mode().IsRegular() || e.Size != info.Size() || e.Size < 0 ||
				e.Size > maxBackupBytes-total || !digestRE.MatchString(e.SHA256) {
				return errors.New("recovery file changed")
			}
			got, err := backupDataFile(ctx, from, to, info)
			if err != nil || got != e.SHA256 {
				return errors.New("recovery file digest mismatch")
			}
			// Data is private to the installation account. Preserve owner
			// executable bits without granting group/other access.
			if e.Private {
				if localfile.CheckPrivate(from) != nil {
					return errors.New("private recovery file permission changed")
				}
				if err = localfile.Protect(to); err != nil || localfile.CheckPrivate(to) != nil {
					return errors.New("cannot restore private data file permissions")
				}
			}
			if err = os.Chmod(to, 0600|e.Mode.Perm()&0100); err != nil {
				return err
			}
			total += e.Size
		default:
			return errors.New("unsupported recovery entry")
		}
	}
	if !directories["."] {
		return errors.New("backup has no root directory")
	}
	return nil
}
