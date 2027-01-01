package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"coordica/internal/domain"
	"coordica/internal/localfile"
	"coordica/internal/store"
)

const preservationWitnessFile = "update-preservation-witness.json"

type updatePreservationWitness struct {
	Schema       int    `json:"schema"`
	SourceCommit string `json:"source_commit"`
	TargetCommit string `json:"target_commit"`
	Digest       string `json:"digest"`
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
	if e != nil || json.Unmarshal(b, &w) != nil || w.Schema != store.DataSchemaVersion || len(w.SourceCommit) != 40 || len(w.TargetCommit) != 40 || len(w.Digest) != 64 {
		return w, false, errors.New("candidate preservation witness is invalid")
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
func (s *Service) WriteUpdateWitness(ctx context.Context, source, target string) error {
	d, e := s.preservedStateDigest(ctx)
	if e != nil {
		return e
	}
	w := updatePreservationWitness{Schema: store.DataSchemaVersion, SourceCommit: source, TargetCommit: target, Digest: d}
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

// VerifyUpdateWitness runs before and after startup recovery, before any
// listener receives permission to admit work. A changed authority or history
// cannot pass readiness. Failure keeps the witness, causing the supervisor
// to roll back to its complete stopped-data backup after positive stop.
func (s *Service) VerifyUpdateWitness(ctx context.Context, commit string, consume bool) error {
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
	r := s.UpdateReadiness(ctx, "activation", true, true)
	if !r.Ready {
		return &domain.UpdateBlocked{Readiness: r}
	}
	if consume {
		return os.Remove(filepath.Join(s.Dir, preservationWitnessFile))
	}
	return nil
}
