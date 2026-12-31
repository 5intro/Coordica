package app

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// ReviseAgreement is a separate explicit Owner action, not a new Leader run.
// The original analysis stays immutable; every active baseline is archived.
func (s *Service) ReviseAgreement(ctx context.Context, a Actor, key string, req domain.AgreementRevisionRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if !boundedText(req.Reason, 4096, true) {
		return nil, domain.Fail("invalid_input", "请填写约定修订原因")
	}
	return s.mutate(ctx, a, key, "initialization.revise_agreement", req, func(tx *store.Tx) (any, error) {
		if err := baselineGate(tx, nil, false); err != nil {
			return nil, err
		}
		current, err := initialization(tx)
		if err != nil {
			return nil, err
		}
		if current.Version != req.ExpectedVersion || current.Digest != req.Digest {
			return nil, domain.Fail("version_conflict", "项目约定已变化，请重新审阅差异")
		}
		prev, next := *current.ApprovedBaseline, req.Baseline
		if reflect.DeepEqual(prev, next) {
			return nil, domain.Fail("invalid_input", "没有约定变更")
		}
		// Textual revision must not implicitly widen execution scope or change checks.
		if !reflect.DeepEqual(prev.Checks, next.Checks) || !reflect.DeepEqual(prev.AllowedRoots, next.AllowedRoots) || !reflect.DeepEqual(prev.ProtectedPaths, next.ProtectedPaths) {
			return nil, domain.Fail("policy_conflict", "独立修订不可改变执行目录、保护路径及有效检查")
		}
		for _, text := range []string{next.Requirements, next.Acceptance, next.Architecture, next.Modules, next.Conventions, next.Testing, next.Functionality, next.Risks} {
			if !boundedText(text, 16384, true) {
				return nil, domain.Fail("invalid_input", "修订后的约定字段必须完整且在长度限制内")
			}
		}
		if err = initializationQuiet(tx); err != nil {
			return nil, err
		}
		busy, err := initializationBusy(tx)
		if err != nil {
			return nil, err
		}
		if busy {
			return nil, domain.Fail("busy", "初始化尚未停止")
		}
		oldDigest := current.Digest
		current.AgreementRevision = &domain.AgreementRevision{PreviousVersion: current.Version, PreviousDigest: current.Digest, Baseline: next, Reason: req.Reason, CreatedAt: s.Now()}
		current.Version++
		current.ApprovedVersion = current.Version
		current.ApprovedBaseline = &next
		current.Digest = initializationDigest(current)
		current.ApprovedDigest = current.Digest
		if err = carryCheckParameterRevision(tx, oldDigest, current.Digest); err != nil {
			return nil, err
		}
		current.Detail = "Owner 已单独确认协作约定修订；未重跑初始化"
		if err = tx.Put("initialization", "current", current); err != nil {
			return nil, err
		}
		if err = tx.Put("initialization_baseline", fmt.Sprint(current.Version), current); err != nil {
			return nil, err
		}
		if err = s.invalidateBaselineTasks(tx); err != nil {
			return nil, err
		}
		if err = s.audit(tx, a, "initialization.agreement_revised", "project", current.Digest); err != nil {
			return nil, err
		}
		return current, s.audit(tx, a, "initialization.confirmed", "project", current.Digest)
	})
}
func (s *Service) AgreementHistory(ctx context.Context, a Actor) ([]domain.Initialization, error) {
	out := []domain.Initialization{}
	if err := owner(a); err != nil {
		return out, err
	}
	err := s.DB.View(ctx, func(tx *store.Tx) error {
		history, e := store.List[domain.Initialization](tx, "initialization_baseline")
		if e != nil {
			return e
		}
		out = append(out, history...)
		sort.Slice(out, func(i, j int) bool { return out[i].Version > out[j].Version })
		return nil
	})
	return out, err
}
