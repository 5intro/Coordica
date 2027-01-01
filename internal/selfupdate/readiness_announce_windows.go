//go:build windows

package selfupdate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"coordica/internal/localfile"
)

// Older supervisors treat a sharing violation as terminal instead of waiting.
// Publish an immutable, fully written and closed announcement using a new
// directory entry, not MoveFileEx's still-open rename handle. The additional
// private name is kept in the intentionally retained incident directory:
// removing it immediately could expose the same inode to another delete
// handle while the legacy supervisor is opening the public name.
func writeReadinessAnnouncement(dir, name string, receipt childReceipt) error {
	if name != "ready.json" && name != "started.json" {
		return errors.New("unsupported readiness announcement")
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	dest := filepath.Join(dir, name)
	match := func() error {
		if err := localfile.CheckPrivate(dest); err != nil {
			return err
		}
		var prior childReceipt
		if err := readControl(dir, name, &prior); err != nil {
			return err
		}
		existing, err := json.Marshal(prior)
		if err != nil || !bytes.Equal(existing, raw) {
			return errors.New("readiness announcement identity changed")
		}
		return nil
	}
	if _, err := os.Lstat(dest); err == nil {
		return match()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(dir, ".readiness-")
	if err != nil {
		return err
	}
	source := f.Name()
	published := false
	defer func() {
		if !published {
			_ = os.Remove(source)
		}
	}()
	if err = localfile.Protect(source); err != nil {
		_ = f.Close()
		return err
	}
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	// Hard-link only the file we exclusively created in the private control
	// directory. Never replace an existing generation or relax its ACL.
	if err = os.Link(source, dest); err != nil {
		if errors.Is(err, os.ErrExist) {
			return match()
		}
		return fmt.Errorf("cannot publish closed readiness receipt on this filesystem: %w", err)
	}
	published = true
	return nil
}
