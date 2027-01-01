package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

type stoppedActivationResult struct {
	ActivationResult
	DataBackup string
	FailedData string
}

// activateStoppedData is the internal activation transaction. Caller must
// already own the installation-wide lease, prove the old program and its
// workers have stopped, and supply a preparedActivation obtained by verifying
// the still-current signed offer. Probe owns the attempted new process; only
// a positively confirmed stop permits restoring its data and old binary.
func activateStoppedData(ctx context.Context, p preparedActivation, data string, probe func() (bool, error)) (stoppedActivationResult, error) {
	var result stoppedActivationResult
	if !filepath.IsAbs(data) || probe == nil {
		return result, errors.New("invalid activation lifecycle")
	}
	rel, err := filepath.Rel(data, p.target)
	if err == nil && filepath.IsLocal(rel) {
		return result, errors.New("executable must be outside mutable data directory")
	}
	if strings.EqualFold(filepath.Clean(data), filepath.Clean(filepath.Dir(p.target))) {
		return result, errors.New("data directory must not be the installation directory")
	}
	backup, err := backupStoppedData(ctx, data)
	if err != nil {
		return result, err
	}
	return activateFromStoppedBackup(ctx, p, data, backup, probe)
}

// Offline maintenance first captures the untouched old data, then creates a
// new version's startup witness. A rollback to a legacy program therefore
// restores the original directory without a foreign witness.
func activateFromStoppedBackup(ctx context.Context, p preparedActivation, data, backup string, probe func() (bool, error)) (stoppedActivationResult, error) {
	var result stoppedActivationResult
	if !filepath.IsAbs(data) || !filepath.IsAbs(backup) || filepath.Dir(data) != filepath.Dir(backup) || probe == nil {
		return result, errors.New("invalid offline recovery lifecycle")
	}
	result.DataBackup = backup
	_, digest, err := readBackupManifest(backup)
	if err != nil {
		return result, err
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	result.ActivationResult, err = replaceStopped(p.target, p.candidate, p.incumbentSHA, p.offer.Artifact, func() (bool, error) {
		stopped, launchErr := probe()
		if launchErr == nil || !stopped {
			return stopped, launchErr
		}
		// Recovery has its own context: cancellation of the upgrade request
		// must not cancel recovery after the executable was already replaced.
		failed, recoverErr := recoverStoppedData(context.Background(), data, backup, digest)
		result.FailedData = failed
		if recoverErr != nil {
			return false, errors.Join(launchErr, fmt.Errorf("data rollback not confirmed: %w", recoverErr))
		}
		return true, launchErr
	})
	return result, err
}
