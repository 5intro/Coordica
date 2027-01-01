package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"coordica/internal/domain"
	"coordica/internal/localfile"
	"coordica/internal/store"
)

const preservationWitnessFile = "update-preservation-witness.json"

type updatePreservationWitness struct {
	Schema         int    `json:"schema"`
	SourceCommit   string `json:"source_commit"`
	TargetCommit   string `json:"target_commit"`
	Digest         string `json:"digest"`
	IdentityDigest string `json:"identity_digest"`
}

func (s *Service) readUpdateWitness() (updatePreservationWitness, bool, error) {
	var w updatePreservationWitness
	path := filepath.Join(s.Dir, preservationWitnessFile)
	info, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return w, false, nil
	}
	if e != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return w, false, errors.New("candidate preservation witness cannot be read safely")
	}
	b, e := os.ReadFile(path)
	if e != nil || json.Unmarshal(b, &w) != nil || w.Schema != store.DataSchemaVersion || len(w.SourceCommit) != 40 || len(w.TargetCommit) != 40 || len(w.Digest) != 64 || len(w.IdentityDigest) != 64 {
		return w, false, errors.New("candidate preservation witness is invalid")
	}
	if _, err := hex.DecodeString(w.IdentityDigest); err != nil {
		return w, false, errors.New("candidate preservation identity witness is invalid")
	}
	return w, true, nil
}
func (s *Service) preservedStateDigest(ctx context.Context) (string, error) {
	var digest string
	e := s.DB.View(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		if !p.Paused {
			return errors.New("candidate preservation requires paused project")
		}
		digest, e = tx.PreservationDigest()
		return e
	})
	return digest, e
}

// WriteUpdateWitness is called only under the frozen admission gate after
// actual stopped receipts and target compatibility were confirmed. It records
// no credentials, only an exact digest of persisted authoritative state.
func (s *Service) WriteUpdateWitness(ctx context.Context, source, target string, identityPaths ...string) error {
	d, e := s.preservedStateDigest(ctx)
	if e != nil {
		return e
	}
	identity, e := s.preservedIdentityDigest(identityPaths)
	if e != nil {
		return e
	}
	w := updatePreservationWitness{IdentityDigest: identity, Schema: store.DataSchemaVersion, SourceCommit: source, TargetCommit: target, Digest: d}
	if prior, exists, e := s.readUpdateWitness(); e != nil {
		return e
	} else if exists {
		if prior == w {
			return nil
		}
		return errors.New("previous candidate preservation witness differs; retain and reconcile before update")
	}
	if len(source) != 40 || len(target) != 40 {
		return errors.New("candidate preservation build identity missing")
	}
	raw, e := json.Marshal(w)
	if e != nil {
		return e
	}
	return localfile.WritePrivate(filepath.Join(s.Dir, preservationWitnessFile), raw)
}

// ErrUpdateWitnessUnresolved means witness ownership cannot be safely
// withdrawn while the original admission gate is closed.
var ErrUpdateWitnessUnresolved = errors.New("update preservation witness unresolved")

// PrepareUpdateWitnessForHandoff writes only a new witness, and returns an
// exact withdrawal closure which may run only on positive absence of the
// supervisor install receipt while the original admission gate is frozen.
func (s *Service) PrepareUpdateWitnessForHandoff(ctx context.Context, source, target string, identityPaths ...string) (func() error, error) {
	return s.prepareUpdateWitnessForHandoff(ctx, source, target, localfile.WritePrivate, identityPaths...)
}
func (s *Service) prepareUpdateWitnessForHandoff(ctx context.Context, source, target string, write func(string, []byte) error, identityPaths ...string) (func() error, error) {
	dirInfo, err := os.Lstat(s.Dir)
	stableDir := func() bool {
		now, e := os.Lstat(s.Dir)
		return e == nil && dirInfo != nil && now.IsDir() && os.SameFile(dirInfo, now)
	}
	if err != nil || !stableDir() {
		return nil, ErrUpdateWitnessUnresolved
	}
	if _, exists, e := s.readUpdateWitness(); exists || e != nil || !stableDir() {
		return nil, ErrUpdateWitnessUnresolved
	}
	d, e := s.preservedStateDigest(ctx)
	if e != nil {
		return nil, e
	}
	i, e := s.preservedIdentityDigest(identityPaths)
	if e != nil {
		return nil, e
	}
	if len(source) != 40 || len(target) != 40 {
		return nil, errors.New("candidate preservation build identity missing")
	}
	w := updatePreservationWitness{Schema: store.DataSchemaVersion, SourceCommit: source, TargetCommit: target, Digest: d, IdentityDigest: i}
	raw, e := json.Marshal(w)
	if e != nil {
		return nil, e
	}
	path := filepath.Join(s.Dir, preservationWitnessFile)
	var writtenIdentity os.FileInfo
	exact := func() bool {
		if !stableDir() {
			return false
		}
		before, e := os.Lstat(path)
		if e != nil || !before.Mode().IsRegular() || before.Size() != int64(len(raw)) || !os.SameFile(before, before) || writtenIdentity != nil && !os.SameFile(writtenIdentity, before) {
			return false
		}
		b, e := os.ReadFile(path)
		if e != nil || !bytes.Equal(b, raw) {
			return false
		}
		after, e := os.Lstat(path)
		return e == nil && os.SameFile(before, after) && before.ModTime().Equal(after.ModTime()) && stableDir()
	}
	withdraw := func() error {
		actual, exists, e := s.readUpdateWitness()
		if e != nil || !exists || actual != w || !exact() {
			return ErrUpdateWitnessUnresolved
		}
		// Do not erase a witness if the state or external identity changed even
		// before this attempted handoff. No automatic receipt is fabricated.
		now, e := s.preservedStateDigest(ctx)
		if e != nil || now != w.Digest {
			return ErrUpdateWitnessUnresolved
		}
		ident, e := s.preservedIdentityDigest(identityPaths)
		if e != nil || ident != w.IdentityDigest {
			return ErrUpdateWitnessUnresolved
		}
		if !exact() {
			return ErrUpdateWitnessUnresolved
		}
		if e = os.Remove(path); e != nil {
			return ErrUpdateWitnessUnresolved
		}
		if _, exists, e = s.readUpdateWitness(); exists || e != nil || !stableDir() {
			return ErrUpdateWitnessUnresolved
		}
		return nil
	}
	e = write(path, raw)
	actual, exists, readErr := s.readUpdateWitness()
	if exists {
		writtenIdentity, err = os.Lstat(path)
		if err != nil || !writtenIdentity.Mode().IsRegular() || !os.SameFile(writtenIdentity, writtenIdentity) {
			return nil, ErrUpdateWitnessUnresolved
		}
	}
	if readErr != nil || !stableDir() || exists && (actual != w || !exact()) {
		return nil, ErrUpdateWitnessUnresolved
	}
	if e != nil {
		if !exists {
			return nil, e
		}
		if err := withdraw(); err != nil {
			return nil, err
		}
		return nil, e
	}
	if !exists {
		return nil, ErrUpdateWitnessUnresolved
	}
	return withdraw, nil
}

// VerifyUpdateWitness runs before and after startup recovery, before any
// listener receives permission to admit work. A changed authority or history
// cannot pass readiness. Failure keeps the witness, causing the supervisor
// to roll back to its complete stopped-data backup after positive stop.
func (s *Service) VerifyUpdateWitness(ctx context.Context, commit string, consume bool, identityPaths ...string) error {
	w, exists, e := s.readUpdateWitness()
	if e != nil || !exists {
		return e
	}
	if commit != w.SourceCommit && commit != w.TargetCommit {
		return errors.New("candidate preservation build mismatch")
	}
	digest, e := s.preservedStateDigest(ctx)
	if e != nil || digest != w.Digest {
		return errors.New("candidate preservation state changed; update startup not admitted")
	}
	identity, e := s.preservedIdentityDigest(identityPaths)
	if e != nil || identity != w.IdentityDigest {
		return errors.New("candidate preservation identity changed; update startup not admitted")
	}
	r := s.UpdateReadiness(ctx, "activation", true, true)
	if !r.Ready {
		return &domain.UpdateBlocked{Readiness: r}
	}
	if consume {
		return os.Remove(filepath.Join(s.Dir, preservationWitnessFile))
	}
	return nil
}

// Bind exact stable local identity and configuration material, including configured
// external files that a stopped-data backup cannot restore. No path or value is
// returned in an error or in the witness. Missing configured files fail closed.
func (s *Service) preservedIdentityDigest(extra []string) (string, error) {
	const maxFile = 4 << 20
	paths := map[string]bool{}
	for _, name := range []string{"owner.token", "center-local-node.token", "network-profiles.json", "relay-tls/center.crt", "relay-tls/center.key", "local-agent/runner.json"} {
		p, err := filepath.Abs(filepath.Join(s.Dir, filepath.FromSlash(name)))
		if err != nil {
			return "", errors.New("update identity path invalid")
		}
		paths[p] = false
	}
	for _, path := range extra {
		if path == "" {
			continue
		}
		p, err := filepath.Abs(path)
		if err != nil {
			return "", errors.New("update identity path invalid")
		}
		paths[p] = true
	}
	ordered := make([]string, 0, len(paths))
	for p := range paths {
		ordered = append(ordered, p)
	}
	sort.Strings(ordered)
	h := sha256.New()
	for _, p := range ordered {
		before, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) && !paths[p] {
			fmt.Fprintf(h, "%d:%s:absent;", len(p), p)
			continue
		}
		if err != nil || !before.Mode().IsRegular() || before.Size() > maxFile {
			return "", errors.New("update identity material unavailable")
		}
		f, err := os.Open(p)
		if err != nil {
			return "", errors.New("update identity material unavailable")
		}
		opened, err := f.Stat()
		if err != nil || !os.SameFile(before, opened) {
			_ = f.Close()
			return "", errors.New("update identity material changed")
		}
		fh := sha256.New()
		n, readErr := io.Copy(fh, io.LimitReader(f, maxFile+1))
		closeErr := f.Close()
		after, statErr := os.Lstat(p)
		if readErr != nil || closeErr != nil || statErr != nil || n != before.Size() || n > maxFile ||
			!os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
			return "", errors.New("update identity material changed")
		}
		fmt.Fprintf(h, "%d:%s:%t:%d:%x;", len(p), p, localfile.CheckPrivate(p) == nil, n, fh.Sum(nil))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
