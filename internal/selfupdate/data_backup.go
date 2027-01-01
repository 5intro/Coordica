package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"coordica/internal/localfile"
)

const maxBackupBytes int64 = 2 << 30
const maxBackupEntries = 25_000

type backupEntry struct {
	Path    string      `json:"path"`
	Mode    fs.FileMode `json:"mode"`
	Size    int64       `json:"size"`
	SHA256  string      `json:"sha256,omitempty"`
	Private bool        `json:"private,omitempty"`
}

type dataBackupManifest struct {
	Version   int           `json:"version"`
	CreatedAt time.Time     `json:"created_at"`
	Entries   []backupEntry `json:"entries"`
}

// backupStoppedData captures a bounded, complete private data directory in a
// sibling recovery directory, without following links or silently skipping
// program state. The installation lifecycle must hold exclusive data ownership
// and prove all associated processes have stopped before calling it. A failed
// backup never permits replacing the executable.
func backupStoppedData(ctx context.Context, data string) (string, error) {
	return backupStoppedDataHeld(ctx, data, nil)
}

// A Windows maintenance owner may hold the original empty lifecycle locks
// throughout the complete backup. These exact empty files are represented
// with their captured metadata rather than reopened through a sharing-locked
// handle; no business state or other file is skipped.
type heldBackupLock struct {
	mode     fs.FileMode
	modified time.Time
	private  bool
}

func backupStoppedDataHeld(ctx context.Context, data string, held map[string]heldBackupLock) (string, error) {
	if !filepath.IsAbs(data) || filepath.Dir(data) == data || filepath.Clean(data) != data {
		return "", errors.New("data backup requires a dedicated absolute directory")
	}
	root, err := os.Lstat(data)
	if err != nil || !root.IsDir() {
		return "", errors.New("data directory is missing or not a real directory")
	}
	stage, err := os.MkdirTemp(filepath.Dir(data), ".coordica-recovery-*")
	if err != nil {
		return "", err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(stage)
		}
	}()
	if err = localfile.Protect(stage); err != nil {
		return "", err
	}
	payload := filepath.Join(stage, "data")
	if err = os.Mkdir(payload, 0700); err != nil {
		return "", err
	}
	m := dataBackupManifest{Version: 1, CreatedAt: time.Now().UTC()}
	var total int64
	seen := map[string]bool{}
	err = filepath.WalkDir(data, func(path string, entry fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		if len(m.Entries) >= maxBackupEntries {
			return errors.New("data backup exceeds entry budget")
		}
		rel, e := filepath.Rel(data, path)
		if e != nil || !filepath.IsLocal(rel) {
			return errors.New("invalid data path")
		}
		info, e := entry.Info()
		if e != nil {
			return e
		}
		record := backupEntry{Path: filepath.ToSlash(rel), Mode: info.Mode()}
		if lock, ok := held[record.Path]; ok {
			// Only the two exact lifecycle mutex files can be represented
			// without opening their exclusive handles.
			if (record.Path != "center.lock" && record.Path != "local-agent/runner.lock") || !info.Mode().IsRegular() || info.Size() != 0 || info.Mode() != lock.mode || !info.ModTime().Equal(lock.modified) {
				return errors.New("held empty maintenance lock changed")
			}
			name := strings.ToLower(record.Path)
			if seen[name] {
				return errors.New("data backup has ambiguous file names")
			}
			seen[name] = true
			record.Private = lock.private
			destination := filepath.Join(payload, rel)
			f, e := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if e != nil {
				return e
			}
			if e = errors.Join(f.Sync(), f.Close()); e != nil {
				return e
			}
			if lock.private {
				if e = localfile.Protect(destination); e != nil || localfile.CheckPrivate(destination) != nil {
					return errors.New("cannot preserve private held-lock metadata")
				}
			}
			record.SHA256 = hex.EncodeToString(sha256.New().Sum(nil))
			m.Entries = append(m.Entries, record)
			return nil
		}

		name := strings.ToLower(record.Path)
		if seen[name] {
			return errors.New("data backup has ambiguous file names")
		}
		seen[name] = true
		if info.IsDir() {
			if rel != "." {
				if e = os.Mkdir(filepath.Join(payload, rel), 0700); e != nil {
					return e
				}
			}
		} else if !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > maxBackupBytes-total {
			return errors.New("data backup contains an unsupported file or exceeds size budget")
		} else {
			record.Size = info.Size()
			record.Private = localfile.CheckPrivate(path) == nil
			destination := filepath.Join(payload, rel)
			record.SHA256, e = backupDataFile(ctx, path, destination, info)
			if e != nil {
				return e
			}
			if record.Private {
				if e = localfile.Protect(destination); e != nil || localfile.CheckPrivate(destination) != nil {
					return errors.New("cannot preserve private data file permissions")
				}
			}
			total += info.Size()
		}
		m.Entries = append(m.Entries, record)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("snapshot stopped data: %w", err)
	}
	for rel := range held {
		if !seen[strings.ToLower(rel)] {
			return "", errors.New("managed lock was absent from complete backup")
		}
	}

	if err = ctx.Err(); err != nil {
		return "", err
	}
	raw, err := json.Marshal(m)
	if err != nil || len(raw) > maxBackupManifest {
		return "", errors.New("backup manifest exceeds size budget")
	}
	f, err := os.OpenFile(filepath.Join(stage, "manifest.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	_, err = f.Write(raw)
	err = errors.Join(err, f.Sync(), f.Close())
	if err != nil {
		return "", err
	}
	complete = true
	return stage, nil
}

type backupReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r backupReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func backupDataFile(ctx context.Context, source, destination string, info fs.FileInfo) (string, error) {
	in, err := openRegular(source)
	if err != nil {
		return "", err
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil || !os.SameFile(opened, info) {
		return "", errors.New("source file changed")
	}
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, hash), io.LimitReader(backupReader{ctx, in}, info.Size()+1))
	err = errors.Join(err, out.Sync(), out.Close())
	if err != nil || n != info.Size() {
		return "", errors.New("source data changed or copy failed")
	}
	after, err := in.Stat()
	if err != nil || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return "", errors.New("source data changed during backup")
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	if err = checkDigest(destination, digest, info.Size()); err != nil {
		return "", err
	}
	return digest, nil
}
