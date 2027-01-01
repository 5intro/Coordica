package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"coordica/internal/domain"
	"coordica/internal/localfile"
	"coordica/internal/store"
)

// InspectOfflineMaintenance requires the existing Owner token to authenticate
// against this exact stopped ledger. No bootstrap, migration, credential
// creation or approval mutation is allowed in this path.
func (s *Service) InspectOfflineMaintenance(ctx context.Context, identityPaths ...string) (domain.UpdateReadiness, string, string, error) {
	var r domain.UpdateReadiness
	path := filepath.Join(s.Dir, "owner.token")
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 256 || localfile.CheckPrivate(path) != nil {
		return r, "", "", errors.New("original private Owner identity unavailable")
	}
	f, e := os.Open(path)
	if e != nil {
		return r, "", "", e
	}
	raw, e := io.ReadAll(io.LimitReader(f, 257))
	e = errors.Join(e, f.Close())
	if e != nil || len(raw) > 256 {
		return r, "", "", errors.New("original Owner identity malformed")
	}
	actor, e := s.Authenticate(ctx, strings.TrimSpace(string(raw)))
	if e != nil || actor.Role != "owner" {
		return r, "", "", errors.New("original Owner identity does not match stopped ledger")
	}
	r = s.UpdateReadiness(ctx, "offline_maintenance", true, true)
	if !r.Ready {
		return r, "", "", nil
	}
	// An absent embedded executor directory is acceptable only if no durable
	// original registration exists. A missing prior local identity is unsafe.
	if _, e = os.Lstat(filepath.Join(s.Dir, "local-agent")); errors.Is(e, os.ErrNotExist) {
		var local centerLocalBinding
		if e = s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("center_local_node", "local", &local) }); !errors.Is(e, domain.ErrNotFound) {
			r.Ready = false
			r.Blockers = append(r.Blockers, domain.UpdateIssue{Code: "local_executor_unavailable", Kind: "runner", Message: "原 Center 本机执行器记录与目录无法核对。", Impact: "可能遗失原执行回执或身份。", Action: "保留原数据，恢复原本机身份及执行器目录后重新预检。"})
			return r, "", "", nil
		}
	} else if e != nil {
		return r, "", "", e
	}
	state, e := s.preservedStateDigest(ctx)
	if e != nil {
		return r, "", "", e
	}
	identity, e := s.preservedIdentityDigest(identityPaths)
	if e != nil {
		return r, "", "", e
	}
	return r, state, identity, nil
}

// Bind the newly introduced witness to the exact explicitly confirmed offline
// preview. The pristine old backup must already exist, and original ownership
// and stop checks must still be held by the trusted maintenance caller.
func (s *Service) WriteOfflineUpdateWitness(ctx context.Context, source, target, expectedState, expectedIdentity string, identityPaths ...string) error {
	r, d, i, e := s.InspectOfflineMaintenance(ctx, identityPaths...)
	if e != nil || !r.Ready || d != expectedState || i != expectedIdentity {
		return errors.New("stopped maintenance state or identity differs from confirmed preview")
	}
	if len(source) != 40 || len(target) != 40 || len(d) != 64 || len(i) != 64 {
		return errors.New("invalid offline maintenance witness")
	}
	if _, existing, e := s.readUpdateWitness(); e != nil || existing {
		return errors.New("prior update preservation witness exists or is unknown")
	}
	raw, e := json.Marshal(updatePreservationWitness{Schema: store.DataSchemaVersion, SourceCommit: source, TargetCommit: target, Digest: d, IdentityDigest: i})
	if e != nil {
		return e
	}
	return localfile.WritePrivate(filepath.Join(s.Dir, preservationWitnessFile), raw)
}

// OfflineMaintenanceLiveAuthority binds project version and the entire ledger
// except only known observation timestamps. No task, candidate, idempotency,
// capability, authorization, history or publication field is omitted.
func (s *Service) OfflineMaintenanceLiveAuthority(ctx context.Context) (digest, id string, version int64, err error) {
	err = s.DB.View(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil || !p.Paused {
			return errors.New("original project is not paused")
		}
		id, version = p.ID, p.Version
		digest, e = tx.MaintenanceLiveDigest()
		return e
	})
	return
}
