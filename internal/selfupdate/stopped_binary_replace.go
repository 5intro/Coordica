package selfupdate

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"time"

	"coordica/internal/localfile"
)

const stoppedReplaceWait = 3 * time.Second
const stoppedReplacePoll = 100 * time.Millisecond

// Windows can retain image/share locks briefly after the stopped process has
// exited. This exception applies ONLY to the already-stopped binary move,
// under the existing installation lease. Never change ACLs, unlink the target,
// force-stop a process, or retry a general filesystem access denial elsewhere.
func retryableStoppedBinaryMove(err error) bool {
	return runtime.GOOS == "windows" && (errors.Is(err, syscall.Errno(5)) || errors.Is(err, syscall.Errno(32)))
}

func replaceVerifiedStoppedBinary(source, target, sourceSHA, targetSHA string, sourceLimit, targetLimit int64) error {
	return retryStoppedBinaryMove(source, target, sourceSHA, targetSHA, sourceLimit, targetLimit, localfile.Replace, retryableStoppedBinaryMove, stoppedReplaceWait, stoppedReplacePoll)
}

// The very first move uses the caller's immediately preceding verification.
// Before any retry, re-verify both regular siblings and exact bytes. A missing
// or changed artifact is not evidence of a transient lock. When the target's
// digest was never established (post-move corruption recovery), preserve the
// original single rollback attempt; never retry against unknown bytes.
func retryStoppedBinaryMove(source, target, sourceSHA, targetSHA string, sourceLimit, targetLimit int64, move func(string, string) error, retryable func(error) bool, window, interval time.Duration) error {
	err := move(source, target)
	if err == nil || targetSHA == "" || !retryable(err) {
		return err
	}
	deadline := time.Now().Add(window)
	for time.Now().Before(deadline) {
		delay := min(interval, time.Until(deadline))
		if delay > 0 {
			time.Sleep(delay)
		}
		if !time.Now().Before(deadline) {
			break
		}
		for _, f := range []struct {
			path, digest string
			limit        int64
		}{
			{source, sourceSHA, sourceLimit}, {target, targetSHA, targetLimit},
		} {
			err = verifyRegularDigest(f.path, f.digest, f.limit)
			if err != nil {
				break
			}
		}
		if err == nil {
			err = move(source, target)
			if err == nil {
				return nil
			}
		}
		if !retryable(err) {
			return fmt.Errorf("stopped binary retry verification/replacement failed: %w", err)
		}
	}
	return fmt.Errorf("stopped binary remains unavailable after bounded retry: %w", err)
}

func verifyRegularDigest(path, digest string, limit int64) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("stopped binary path is not a regular file")
	}
	return checkDigest(path, digest, limit)
}
