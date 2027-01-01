package selfupdate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"coordica/internal/localfile"
)

const childControlEnv = "COORDICA_SUPERVISED_CONTROL"
const childNonceEnv = "COORDICA_SUPERVISED_NONCE"
const childTimeout = 30 * time.Second

type childReceipt struct {
	Nonce string `json:"nonce"`
	PID   int    `json:"pid"`
	Build Build  `json:"build"`
}

type installRequest struct {
	Nonce      string `json:"nonce"`
	OfferID    string `json:"offer_id"`
	Signed     []byte `json:"signed"`
	StagedName string `json:"staged_name"`
}

// SupervisedChild is configured only from the local launcher process; the
// HTTP request never controls the handoff directory or process command.
type SupervisedChild struct {
	dir, nonce      string
	controlIdentity os.FileInfo
}

func ChildFromEnvironment() (*SupervisedChild, error) {
	dir, nonce := os.Getenv(childControlEnv), os.Getenv(childNonceEnv)
	if dir == "" && nonce == "" {
		return nil, nil
	}
	if !filepath.IsAbs(dir) || !digestRE.MatchString(nonce) {
		return nil, errors.New("invalid supervised child configuration")
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !os.SameFile(info, info) {
		return nil, errors.New("supervised control directory unavailable")
	}
	// SameFile(info, info) above eagerly pins the Windows file ID; Lstat
	// alone may defer opening the original path until comparison.
	return &SupervisedChild{dir: dir, nonce: nonce, controlIdentity: info}, nil
}

// Ready is called when the child's actual listeners are bound and recovery is
// complete, before admitting new work. No autonomous restart request can be
// inferred from a stale receipt from a different child generation.
func (c *SupervisedChild) Ready(ctx context.Context) error {
	return c.handshake(ctx, "ready.json", "permit.json")
}

// Started is sent only after the bound console actually serves health. New
// work is still excluded by the startup admission gate until the final permit.
func (c *SupervisedChild) Started(ctx context.Context) error {
	return c.handshake(ctx, "started.json", "active.json")
}
func (c *SupervisedChild) handshake(ctx context.Context, announce, permitName string) error {
	if c == nil {
		return nil
	}
	build := CurrentBuild()
	// Prior supervisors strictly decode the receipt. Release tag is presentation-only.
	build.Tag = ""
	if err := writeReadinessAnnouncement(c.dir, announce, childReceipt{Nonce: c.nonce, PID: os.Getpid(), Build: build}); err != nil {
		return err
	}
	limit, cancel := context.WithTimeout(ctx, childTimeout)
	defer cancel()
	for {
		var permit childReceipt
		err := readControl(c.dir, permitName, &permit)
		if err == nil {
			if permit.Nonce != c.nonce || permit.PID != os.Getpid() || !equalBuild(permit.Build, CurrentBuild()) {
				return errors.New("incorrect supervisor readiness permit")
			}
			return nil
		}
		if !waitingForReceipt(err) {
			return err
		}
		select {
		case <-limit.Done():
			return limit.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Windows can expose the new name before MoveFileEx releases its handle.
// Only the two-way readiness polls may wait for this sharing violation.
// Keep the original deadline and validate the entire receipt after opening.
func waitingForReceipt(err error) bool {
	const sharingViolation = syscall.Errno(32) // Windows ERROR_SHARING_VIOLATION
	return errors.Is(err, os.ErrNotExist) ||
		(runtime.GOOS == "windows" && errors.Is(err, sharingViolation))
}

// RequestInstall is a handoff receipt, not a stop command. Call only after
// admission is fenced and all work has been proven quiet. The child must then
// shut down cleanly; the parent never replaces a running program.
// ErrHandoffUnresolved means the original receipt may have been committed, or
// its corresponding durable witness cannot safely be withdrawn. Admission
// must remain closed until the original supervisor reconciles the state.
var ErrHandoffUnresolved = errors.New("supervised install handoff unresolved")

type installReceiptState int

const (
	installReceiptUnknown installReceiptState = iota
	installReceiptAbsent
	installReceiptExact
)

// Inspect only the original private control directory and active receipt.
// Missing install.json in a missing/replaced directory is not proof of absence.
func (c *SupervisedChild) inspectInstall(expected *installRequest) installReceiptState {
	if c == nil || c.controlIdentity == nil {
		return installReceiptUnknown
	}
	stable := func() bool {
		info, e := os.Lstat(c.dir)
		if e != nil || !info.IsDir() || !os.SameFile(info, c.controlIdentity) {
			return false
		}
		var active childReceipt
		return readControl(c.dir, "active.json", &active) == nil && active.Nonce == c.nonce && active.PID == os.Getpid() && equalBuild(active.Build, CurrentBuild())
	}
	if !stable() {
		return installReceiptUnknown
	}
	path := filepath.Join(c.dir, "install.json")
	info, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		if stable() {
			return installReceiptAbsent
		}
		return installReceiptUnknown
	}
	if e != nil || !info.Mode().IsRegular() || !os.SameFile(info, info) {
		return installReceiptUnknown
	}
	var found installRequest
	if readControl(c.dir, "install.json", &found) != nil || !stable() {
		return installReceiptUnknown
	}
	after, e := os.Lstat(path)
	if e != nil || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) || info.Size() != after.Size() {
		return installReceiptUnknown
	}
	if expected != nil && found.Nonce == expected.Nonce && found.OfferID == expected.OfferID && found.StagedName == expected.StagedName && bytes.Equal(found.Signed, expected.Signed) {
		return installReceiptExact
	}
	return installReceiptUnknown
}
func (c *SupervisedChild) EnsureInstallAbsent() error {
	if c.inspectInstall(nil) != installReceiptAbsent {
		return ErrHandoffUnresolved
	}
	return nil
}
func (c *SupervisedChild) RequestInstall(offerID string, signed []byte, stagedPath string) error {
	return c.requestInstall(offerID, signed, stagedPath, writeControl)
}
func (c *SupervisedChild) requestInstall(offerID string, signed []byte, stagedPath string, write func(string, string, any) error) error {
	if c == nil || !digestRE.MatchString(offerID) || len(signed) == 0 || len(signed) > maxManifest || !filepath.IsAbs(stagedPath) {
		return errors.New("invalid supervised update handoff")
	}
	if e := c.EnsureInstallAbsent(); e != nil {
		return e
	}
	expected := installRequest{Nonce: c.nonce, OfferID: offerID, Signed: append([]byte(nil), signed...), StagedName: filepath.Base(stagedPath)}
	e := write(c.dir, "install.json", expected)
	// A write can fail after the atomic replacement. A positive matching receipt
	// is the same handoff, not an invitation to overwrite or submit it again.
	switch c.inspectInstall(&expected) {
	case installReceiptExact:
		return nil
	case installReceiptAbsent:
		if e != nil {
			return e
		}
	}
	return ErrHandoffUnresolved
}

func writeControl(dir, name string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return localfile.WritePrivate(filepath.Join(dir, name), raw)
}
func readControl(dir, name string, value any) error {
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 2*maxManifest+1))
	if err != nil || len(raw) > 2*maxManifest {
		return errors.New("invalid supervisor receipt size")
	}
	return strict(raw, value)
}

// ValidateInstall repeats signature and actual executable verification before
// the child is stopped. The supervisor repeats these checks after exit.
func (c *SupervisedChild) ValidateInstall(apiVersion, offerID string, signed []byte, stagedPath string) error {
	target, err := os.Executable()
	if err != nil {
		return err
	}
	_, err = prepareActivation(signed, ConfiguredKey(), time.Now(), CurrentBuild(), apiVersion, offerID, target, stagedPath)
	return err
}

func equalBuild(a, b Build) bool {
	return a.Commit == b.Commit && a.Time.Equal(b.Time) && a.Platform == b.Platform && a.Clean == b.Clean
}

// ClearChildEnvironment prevents managed child metadata from propagating to spawned harnesses.
func ClearChildEnvironment() { _ = os.Unsetenv(childControlEnv); _ = os.Unsetenv(childNonceEnv) }
