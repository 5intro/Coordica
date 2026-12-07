package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"coordica/internal/domain"
	"coordica/internal/store"
)

const dshResumeAuthorizationKind = "dsh_resume_authorization"

func (s *Service) ReportDSHResumeEvidence(ctx context.Context, a Actor, key, runID string,
	evidence domain.DSHResumeEvidence,
) (json.RawMessage, error) {
	if a.Role != "node" {
		return nil, domain.Fail("forbidden", "需要原配对 Runner")
	}
	if evidence.Scope.RunID != runID || evidence.Scope.BindingGeneration != 1 ||
		!validDSHProofDigest(evidence.LocalProofDigest) || !validDSHProofDigest(evidence.NativeSessionDigest) {
		return nil, domain.Fail("invalid_input", "需要原 Binding 的停止与轮次证据")
	}
	var record domain.DSHResumeAuthorization
	var link domain.DSHBindingLink
	check := func(tx *store.Tx) error {
		var err error
		var nativeDigest string
		link, nativeDigest, err = currentDSHResumeLink(tx, a, runID)
		if err != nil {
			return err
		}
		if !dshResumeEvidenceMatches(evidence, link, nativeDigest) {
			return domain.Fail("conflict", "证据必须对应同一原分配和映射")
		}
		record, err = loadDSHResumeAuthorization(tx, runID)
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if record.State != domain.DSHResumeEvidenceVerified {
			return domain.Fail("conflict", "这次原分配已有续接授权")
		}
		if record.Evidence != evidence && record.Evidence.LinkRevision >= link.Revision {
			return domain.Fail("conflict", "此映射已有不同的 Runner 证据")
		}
		return nil
	}
	return s.mutateWithCheck(ctx, a, key, "dsh.resume_evidence."+runID, evidence, check, func(tx *store.Tx) (any, error) {
		if record.ID != "" && record.Evidence == evidence {
			return record, nil
		}
		record := domain.DSHResumeAuthorization{ID: ID("dsh_resume_"), TaskID: link.TaskID,
			Evidence: evidence, State: domain.DSHResumeEvidenceVerified}
		return s.saveDSHResume(tx, a, "dsh.resume_evidence_verified", record)
	})
}

func (s *Service) AuthorizeDSHResume(ctx context.Context, a Actor, key, runID string,
	decision domain.DSHResumeDecision,
) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	var record domain.DSHResumeAuthorization
	check := func(tx *store.Tx) error {
		var err error
		record, err = scopedDSHResume(tx, a, runID)
		if err != nil {
			return err
		}
		if record.ID != decision.EvidenceID || record.Evidence.LinkRevision != decision.ExpectedLinkRevision ||
			(record.State != domain.DSHResumeEvidenceVerified && record.State != domain.DSHResumeAuthorized) {
			return domain.Fail("conflict", "需要当前未领取的 Runner 证据")
		}
		return nil
	}
	return s.mutateWithCheck(ctx, a, key, "dsh.resume_authorize."+runID, decision, check, func(tx *store.Tx) (any, error) {
		if record.State == domain.DSHResumeAuthorized {
			return nil, domain.Fail("conflict", "已授权这次续接")
		}
		record.State = domain.DSHResumeAuthorized
		return s.saveDSHResume(tx, a, "dsh.resume_authorized", record)
	})
}

func (s *Service) ClaimDSHResume(ctx context.Context, a Actor, key, runID string,
	claim domain.DSHResumeClaim,
) (json.RawMessage, error) {
	if a.Role != "node" {
		return nil, domain.Fail("forbidden", "需要原配对 Runner")
	}
	var record domain.DSHResumeAuthorization
	check := func(tx *store.Tx) error {
		var err error
		record, err = scopedDSHResume(tx, a, runID)
		if err != nil {
			return err
		}
		if err := requireFreeDSHSlot(tx, a.NodeID); err != nil {
			return err
		}
		expected := domain.DSHResumeAuthorized
		if claim.Workbench {
			if !claim.Execute {
				return domain.Fail("invalid_input", "工作台请求只接受执行领取")
			}
			if err := requireDSHWorkbenchRunner(tx, a.NodeID); err != nil {
				return err
			}
			if err := requireDSHWorkbenchIdle(tx, a.NodeID); err != nil {
				return err
			}
			expected = domain.DSHResumeRequested
		}
		// Recheck before idempotency replay. A lost response is resolved by
		// reading the claim record; it never makes the authorization reusable.
		if record.ID != claim.AuthorizationID || record.Evidence != claim.Evidence || record.State != expected || record.Workbench != claim.Workbench {
			return domain.Fail("conflict", "需要原版本的未领取续接授权及同一份本机证据")
		}
		return nil
	}
	return s.mutateWithCheck(ctx, a, key, "dsh.resume_claim."+runID, claim, check, func(tx *store.Tx) (any, error) {
		if claim.Execute {
			record.State = domain.DSHResumeDispatchPending
			return s.saveDSHResume(tx, a, "dsh.resume_dispatch_pending", record)
		}
		record.State = domain.DSHResumeClaimed
		return s.saveDSHResume(tx, a, "dsh.resume_claim_recorded", record)
	})
}

func (s *Service) DSHResumeAuthorization(ctx context.Context, a Actor, runID string) (domain.DSHResumeAuthorization, error) {
	var record domain.DSHResumeAuthorization
	err := s.DB.View(ctx, func(tx *store.Tx) error {
		var err error
		record, err = scopedDSHResume(tx, a, runID)
		var denied *domain.Error
		if !errors.As(err, &denied) || denied.Code != "authorization_changed" {
			return err
		}
		// The normal read has already verified the caller, original node,
		// Task/Run versions and stop. A paused project cannot start work,
		// but its already-issued dispatch can still have an outstanding receipt.
		current, readErr := loadDSHResumeAuthorization(tx, runID)
		if errors.Is(readErr, domain.ErrNotFound) {
			return err
		}
		if readErr != nil {
			return readErr
		}
		if current.Evidence.Scope.RunID != runID || (a.Role == "node" && a.NodeID != current.Evidence.Scope.NodeID) {
			return domain.ErrNotFound
		}
		if current.Followup.Dispatch.ID == "" {
			return err
		}
		switch current.Followup.Dispatch.State {
		case domain.DSHDispatchSending, domain.DSHDispatchUnknown, domain.DSHDispatchSettled:
			if checkErr := checkDSHReportAssignment(tx, current); checkErr != nil {
				return checkErr
			}
			record = current
			return nil
		}
		return err
	})
	return record, err
}

func scopedDSHResume(tx *store.Tx, a Actor, runID string) (domain.DSHResumeAuthorization, error) {
	link, nativeDigest, err := currentDSHResumeLink(tx, a, runID)
	if err != nil {
		return domain.DSHResumeAuthorization{}, err
	}
	record, err := loadDSHResumeAuthorization(tx, runID)
	if err != nil {
		return domain.DSHResumeAuthorization{}, err
	}
	if record.TaskID != link.TaskID || !dshResumeEvidenceMatches(record.Evidence, link, nativeDigest) {
		return domain.DSHResumeAuthorization{}, domain.Fail("version_conflict", "Runner 证据或原映射已失效")
	}
	if a.Role == "node" && record.Workbench && record.State == domain.DSHResumeDispatchPending {
		if err := requireDSHWorkbenchRunner(tx, a.NodeID); err != nil {
			return domain.DSHResumeAuthorization{}, err
		}
		if err := requireDSHWorkbenchIdle(tx, a.NodeID); err != nil {
			return domain.DSHResumeAuthorization{}, err
		}
	}
	return record, nil
}

func currentDSHResumeLink(tx *store.Tx, a Actor, runID string) (domain.DSHBindingLink, string, error) {
	var nodeID string
	if a.Role == "node" {
		node, err := nodeConsoleActor(tx, a)
		if err != nil {
			return domain.DSHBindingLink{}, "", err
		}
		nodeID = node.ID
	} else if err := owner(a); err != nil {
		return domain.DSHBindingLink{}, "", err
	}
	link, err := getDSHBindingLink(tx, runID)
	if err != nil {
		return domain.DSHBindingLink{}, "", err
	}
	if nodeID != "" && link.Scope.NodeID != nodeID {
		return domain.DSHBindingLink{}, "", domain.ErrNotFound
	}
	if link.Scope.RunID != runID || link.Status != domain.DSHBindingLinkPending || link.Correction != nil {
		return domain.DSHBindingLink{}, "", domain.Fail("conflict", "原映射仍在纠正或已变化")
	}
	if err := checkDSHBindingLink(tx, link.TaskID, link.Scope); err != nil {
		return domain.DSHBindingLink{}, "", err
	}
	var run domain.Run
	if err := tx.Get("run", runID, &run); err != nil {
		return domain.DSHBindingLink{}, "", err
	}
	if run.SessionID == "" {
		return domain.DSHBindingLink{}, "", domain.Fail("conflict", "Center 缺少原生会话交接回执")
	}
	return link, Hash(run.SessionID), nil
}

func dshResumeEvidenceMatches(evidence domain.DSHResumeEvidence, link domain.DSHBindingLink, nativeDigest string) bool {
	return evidence.LinkRevision == link.Revision && evidence.Scope == link.Scope && evidence.NativeSessionDigest == nativeDigest
}

func loadDSHResumeAuthorization(tx *store.Tx, runID string) (domain.DSHResumeAuthorization, error) {
	var record domain.DSHResumeAuthorization
	err := tx.Get(dshResumeAuthorizationKind, runID, &record)
	return record, err
}

func (s *Service) saveDSHResume(tx *store.Tx, a Actor, kind string, record domain.DSHResumeAuthorization) (domain.DSHResumeAuthorization, error) {
	runID := record.Evidence.Scope.RunID
	if (record.Followup.State == domain.DSHFollowupAuthorized || record.Followup.State == domain.DSHFollowupPrepareRequested) && record.State != domain.DSHResumeAuthorized {
		if record.Followup.State == domain.DSHFollowupPrepareRequested {
			if err := tx.Delete(dshPreparationQueue, runID); err != nil {
				return domain.DSHResumeAuthorization{}, err
			}
		}
		record.Followup.State = domain.DSHFollowupExpired
		if err := tx.Delete(dshFollowupInputKind, record.Followup.ID); err != nil {
			return domain.DSHResumeAuthorization{}, err
		}
	}
	if err := tx.Put(dshResumeAuthorizationKind, runID, record); err != nil {
		return domain.DSHResumeAuthorization{}, err
	}
	return record, s.audit(tx, a, kind, runID, record.ID)
}

func validDSHProofDigest(value string) bool {
	if len(value) != 64 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
