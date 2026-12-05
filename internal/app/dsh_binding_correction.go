package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"coordica/internal/domain"
	"coordica/internal/store"
)

const dshBindingLinkHistoryKind = "dsh_binding_link_history"

// StageDSHBindingLinkCorrection accepts a proposal from the original paired
// Runner. Center checks the original settlement, but the local evidence's
// provenance depends on the trusted Runner. The proposal grants no authority.
func (s *Service) StageDSHBindingLinkCorrection(ctx context.Context, a Actor, key, runID string, report domain.DSHBindingLinkCorrectionReport) (json.RawMessage, error) {
	if a.Role != "node" {
		return nil, domain.Fail("forbidden", "只有原 Runner 可以提交 DSH 纠正建议")
	}
	if report.Scope.RunID != runID || report.ExpectedRevision < 1 || report.Scope.BindingGeneration != 1 ||
		report.Scope.BindingVersion < 1 || !dshBindingSelector(report.Scope.BindingID) || len(report.NativeSessionDigest) != 64 {
		return nil, domain.Fail("invalid_input", "需要原分配和已核验的 DSH Binding 选择器")
	}
	var link domain.DSHBindingLink
	check := func(tx *store.Tx) error {
		node, err := nodeConsoleActor(tx, a)
		if err != nil {
			return err
		}
		link, err = getDSHBindingLink(tx, runID)
		if err != nil {
			return err
		}
		if link.Scope.NodeID != node.ID {
			return domain.ErrNotFound
		}
		if err := checkPendingDSHCorrection(tx, link, report.ExpectedRevision); err != nil {
			return err
		}
		if report.Scope == link.Scope || !sameDSHLinkAssignment(link.Scope, report.Scope) {
			return domain.Fail("conflict", "仅可纠正同一原分配的错误 Binding")
		}
		var run domain.Run
		if err := tx.Get("run", runID, &run); err != nil {
			return err
		}
		if run.SessionID == "" || Hash(run.SessionID) != report.NativeSessionDigest {
			return domain.Fail("conflict", "原 Run 的原生会话回执不匹配")
		}
		if link.Correction != nil && link.Correction.Scope != report.Scope {
			return domain.Fail("conflict", "此映射版本已有另一条纠正建议")
		}
		return nil
	}
	return s.mutateWithCheck(ctx, a, key, "dsh.binding_link_stage."+runID, report, check, func(tx *store.Tx) (any, error) {
		if link.Correction != nil {
			return link, nil
		}
		link.Correction = &domain.DSHBindingLinkCorrection{ID: ID("dsh_correction_"), Scope: report.Scope}
		if err := tx.Put(dshBindingLinkKind, runID, link); err != nil {
			return nil, err
		}
		return link, s.audit(tx, a, "dsh.binding_correction_staged", link.TaskID, dshCorrectionAudit(runID, link))
	})
}

func (s *Service) ConfirmDSHBindingLinkCorrection(ctx context.Context, a Actor, key, runID string, confirm domain.DSHBindingLinkCorrectionConfirm) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if confirm.ExpectedRevision < 1 || confirm.ExpectedRevision >= math.MaxInt64 || confirm.CorrectionID == "" {
		return nil, domain.Fail("invalid_input", "需指定当前映射版本和原 Runner 的纠正建议")
	}
	var link domain.DSHBindingLink
	var replayOnly bool
	check := func(tx *store.Tx) error {
		var err error
		link, err = getDSHBindingLink(tx, runID)
		if err != nil {
			return err
		}
		if link.Revision == confirm.ExpectedRevision+1 && link.Correction == nil && link.Status == domain.DSHBindingLinkPending {
			// Allow only the original idempotency receipt while the exact
			// replacement still owns the original assignment.
			var replaced domain.DSHBindingLink
			if err := tx.Get(dshBindingLinkHistoryKind, dshLinkRevisionKey(runID, confirm.ExpectedRevision), &replaced); err != nil {
				return err
			}
			if replaced.Correction == nil || replaced.Correction.ID != confirm.CorrectionID ||
				replaced.TaskID != link.TaskID || replaced.Correction.Scope != link.Scope {
				return domain.Fail("version_conflict", "映射版本已变化，请刷新")
			}
			replayOnly = true
			return checkDSHBindingLink(tx, link.TaskID, link.Scope)
		}
		if err := checkPendingDSHCorrection(tx, link, confirm.ExpectedRevision); err != nil {
			return err
		}
		if link.Correction == nil || link.Correction.ID != confirm.CorrectionID ||
			!sameDSHLinkAssignment(link.Scope, link.Correction.Scope) {
			return domain.Fail("conflict", "纠正建议已变化，请重新读取待核验映射")
		}
		return nil
	}
	return s.mutateWithCheck(ctx, a, key, "dsh.binding_link_confirm."+runID, confirm, check, func(tx *store.Tx) (any, error) {
		if replayOnly {
			return nil, domain.Fail("version_conflict", "映射版本已变化，请刷新")
		}
		if err := tx.Put(dshBindingLinkHistoryKind, dshLinkRevisionKey(runID, link.Revision), link); err != nil {
			return nil, err
		}
		replacement := domain.DSHBindingLink{TaskID: link.TaskID, Scope: link.Correction.Scope,
			Status: domain.DSHBindingLinkPending, Revision: link.Revision + 1}
		if err := tx.Put(dshBindingLinkKind, runID, replacement); err != nil {
			return nil, err
		}
		return replacement, s.audit(tx, a, "dsh.binding_correction_confirmed", link.TaskID, dshCorrectionAudit(runID, link))
	})
}

func dshLinkRevisionKey(runID string, revision int64) string {
	return fmt.Sprintf("%s:%d", runID, revision)
}

func checkPendingDSHCorrection(tx *store.Tx, link domain.DSHBindingLink, expectedRevision int64) error {
	if link.Revision != expectedRevision {
		return domain.Fail("version_conflict", "映射版本已变化，请刷新")
	}
	if link.Status != domain.DSHBindingLinkPending || link.Revision >= math.MaxInt64 {
		return domain.Fail("conflict", "仅可纠正待核验的映射")
	}
	record, err := loadDSHResumeAuthorization(tx, link.Scope.RunID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	if err == nil && record.State != domain.DSHResumeEvidenceVerified {
		return domain.Fail("conflict", "映射已有续接授权，不能变更")
	}
	return checkDSHBindingLink(tx, link.TaskID, link.Scope)
}

func sameDSHLinkAssignment(original, proposal domain.DSHBindingLinkRequest) bool {
	original.BindingID = proposal.BindingID
	original.BindingVersion = proposal.BindingVersion
	original.BindingGeneration = proposal.BindingGeneration
	return original == proposal
}

func dshCorrectionAudit(runID string, link domain.DSHBindingLink) string {
	return fmt.Sprintf("run=%s revision=%d correction=%s", runID, link.Revision, link.Correction.ID)
}
