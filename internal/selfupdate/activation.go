package selfupdate

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"coordica/internal/localfile"
)

// ActivationResult deliberately distinguishes failure before replacement,
// successful replacement, and a failed probe whose rollback is not confirmed.
type ActivationResult struct {
	State  string
	Backup string
}

// replaceStopped performs the binary transaction only after the caller has
// acquired the installation maintenance lock, established process shutdown,
// validated candidate build provenance and saved a recoverable data backup.
// Neither the HTTP handler nor Stage calls it directly. probe must report
// whether an attempted launch is confirmed stopped and its data safe to
// roll back if it returns an error.
func replaceStopped(target, candidate, expectedOldSHA string, a Artifact, probe func() (stopped bool, err error)) (ActivationResult, error) {
	var result ActivationResult
	if !filepath.IsAbs(target) || !filepath.IsAbs(candidate) || target == candidate || probe == nil || !digestRE.MatchString(expectedOldSHA) {
		return result, errors.New("invalid stopped activation input")
	}
	if a.Size <= 0 || a.Size > maxArtifact || !digestRE.MatchString(a.SHA256) {
		return result, errors.New("invalid release artifact identity")
	}
	oldInfo, err := os.Lstat(target)
	if err != nil || !oldInfo.Mode().IsRegular() {
		return result, errors.New("installed executable is unavailable or not a regular file")
	}
	proposed, err := os.Lstat(candidate)
	if err != nil || !proposed.Mode().IsRegular() {
		return result, errors.New("staged artifact is unavailable or not a regular file")
	}
	// Use sibling files so final replacement cannot cross volume boundaries.
	backup, err := copyForReplace(target, filepath.Dir(target), ".coordica-previous-*", oldInfo.Mode().Perm(), func(r io.Reader, w io.Writer) error { return copyDigest(r, w, expectedOldSHA, maxArtifact) })
	if err != nil {
		return result, fmt.Errorf("backup installed binary: %w", err)
	}
	result.Backup = backup
	next, err := copyForReplace(candidate, filepath.Dir(target), ".coordica-incoming-*", oldInfo.Mode().Perm(), func(r io.Reader, w io.Writer) error { return verifyArtifact(r, w, a) })
	if err != nil {
		return result, fmt.Errorf("stage replacement: %w", err)
	}
	defer os.Remove(next)
	// Validate the incumbent again immediately before committing the replacement.
	if err = checkDigest(target, expectedOldSHA, maxArtifact); err != nil {
		return result, fmt.Errorf("installed binary changed: %w", err)
	}
	if err = replaceVerifiedStoppedBinary(next, target, a.SHA256, expectedOldSHA, a.Size, maxArtifact); err != nil {
		return result, fmt.Errorf("replace stopped binary: %w", err)
	}
	result.State = "replaced"
	if err = checkDigest(target, a.SHA256, a.Size); err != nil {
		return result, rollbackStopped(target, backup, expectedOldSHA, "", oldInfo.Mode().Perm(), &result, err)
	}
	stopped, err := probe()
	if err == nil {
		result.State = "ready"
		return result, nil
	}
	if !stopped {
		result.State = "rollback_blocked"
		return result, fmt.Errorf("new process stop or safe data rollback not confirmed; keep binary backup: %w", err)
	}
	return result, rollbackStopped(target, backup, expectedOldSHA, a.SHA256, oldInfo.Mode().Perm(), &result, err)
}

func rollbackStopped(target, backup, digest, currentSHA string, mode os.FileMode, result *ActivationResult, reason error) error {
	result.State = "rollback_blocked"
	restored, err := copyForReplace(backup, filepath.Dir(target), ".coordica-restore-*", mode, func(r io.Reader, w io.Writer) error { return copyDigest(r, w, digest, maxArtifact) })
	if err != nil {
		return errors.Join(reason, fmt.Errorf("restore previous binary: %w", err))
	}
	defer os.Remove(restored)
	if err = replaceVerifiedStoppedBinary(restored, target, digest, currentSHA, maxArtifact, maxArtifact); err != nil {
		return errors.Join(reason, fmt.Errorf("rollback binary: %w", err))
	}
	if err = checkDigest(target, digest, maxArtifact); err != nil {
		return errors.Join(reason, fmt.Errorf("rollback verification: %w", err))
	}
	result.State = "rolled_back"
	return reason
}
func copyForReplace(source, dir, pattern string, mode os.FileMode, copyVerified func(io.Reader, io.Writer) error) (string, error) {
	f, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer f.Close()
	out, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	path := out.Name()
	keep := false
	defer func() {
		_ = out.Close()
		if !keep {
			_ = os.Remove(path)
		}
	}()
	if err = localfile.Protect(path); err != nil {
		return "", err
	}
	if err = copyVerified(f, out); err != nil {
		return "", err
	}
	if err = out.Chmod(mode); err != nil {
		return "", err
	}
	if err = out.Sync(); err != nil {
		return "", err
	}
	if err = out.Close(); err != nil {
		return "", err
	}
	keep = true
	return path, nil
}
func copyDigest(r io.Reader, w io.Writer, expected string, limit int64) error {
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, hash), io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}
	if n > limit || hex.EncodeToString(hash.Sum(nil)) != expected {
		return errors.New("binary identity mismatch")
	}
	return nil
}
func checkDigest(path, expected string, limit int64) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return copyDigest(f, io.Discard, expected, limit)
}
