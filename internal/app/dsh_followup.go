package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// Only the one-time, original-node delivery returns the text. Readable
// receipts, audit events and idempotency responses contain its digest.
const dshFollowupInputKind = "dsh_followup_input"

func (s *Service) AuthorizeDSHFollowup(ctx context.Context, a Actor, key, runID string, in domain.DSHFollowupDecision) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if len(in.Input) > 64<<10 || !utf8.ValidString(in.Input) || strings.TrimSpace(in.Input) == "" || Hash(in.Input) != in.InputSHA256 {
		return nil, domain.Fail("invalid_input", "需要准确的第二问正文及其 UTF-8 SHA-256（最多 64 KiB）")
	}
	var record domain.DSHResumeAuthorization
	check := func(tx *store.Tx) error {
		var err error
		record, err = scopedDSHResume(tx, a, runID)
		if err != nil {
			return err
		}
		if in.PrepareOnly {
			if err := requireDSHPreparation(tx, record.Evidence.Scope.NodeID); err != nil {
				return err
			}
			if record.Followup.ID != "" {
				return domain.Fail("conflict", "这次第二问已登记；请读回原记录")
			}
		}
		if record.ID != in.EvidenceID || record.Evidence.LinkRevision != in.ExpectedLinkRevision ||
			record.Followup.ID != "" && (record.Followup.State != domain.DSHFollowupAuthorized || record.Followup.InputSHA256 != in.InputSHA256) {
			return domain.Fail("conflict", "原分配、第二问或已登记的授权已变化")
		}
		return checkDSHFollowupResources(tx, record)
	}
	return s.mutateWithCheck(ctx, a, key, "dsh.followup_authorize."+runID, in, check, func(tx *store.Tx) (any, error) {
		if record.Followup.ID != "" {
			return record, nil
		}
		record.Followup = domain.DSHFollowupConfirmation{ID: ID("dsh_input_"), State: domain.DSHFollowupAuthorized, InputSHA256: in.InputSHA256}
		if in.PrepareOnly {
			record.Followup.State = domain.DSHFollowupPrepareRequested
			record.Followup.ExpiresAtMS = s.Now().Add(time.Minute).UnixMilli()
			if err := tx.Put(dshPreparationQueue, runID, runID); err != nil {
				return nil, err
			}
		}
		if err := tx.Put(dshFollowupInputKind, record.Followup.ID, in.Input); err != nil {
			return nil, err
		}
		event := "dsh.followup_authorized"
		if in.PrepareOnly {
			event = "dsh.followup_preparation_requested"
		}
		return s.saveDSHFollowup(tx, a, event, record)
	})
}

func (s *Service) RevokeDSHFollowup(ctx context.Context, a Actor, key, runID string, in domain.DSHFollowupReference) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	var record domain.DSHResumeAuthorization
	check := func(tx *store.Tx) error {
		var err error
		// An Owner may withdraw an exact unconsumed input even after the
		// node was revoked or the task lost execution authority.
		record, err = loadDSHResumeAuthorization(tx, runID)
		if err != nil {
			return err
		}
		if record.Evidence.Scope.RunID != runID || record.Followup.ID == "" || record.Followup.ID != in.ConfirmationID || record.Followup.InputSHA256 != in.InputSHA256 ||
			(record.Followup.State != domain.DSHFollowupAuthorized && record.Followup.State != domain.DSHFollowupRevoked && record.Followup.State != domain.DSHFollowupPrepareRequested) {
			return domain.Fail("conflict", "需要尚未领取的原第二问授权")
		}
		return nil
	}
	return s.mutateWithCheck(ctx, a, key, "dsh.followup_revoke."+runID, in, check, func(tx *store.Tx) (any, error) {
		if record.Followup.State == domain.DSHFollowupRevoked {
			return record, nil
		}
		if err := tx.Delete(dshFollowupInputKind, record.Followup.ID); err != nil {
			return nil, err
		}
		record.Followup.State = domain.DSHFollowupRevoked
		return s.saveDSHFollowup(tx, a, "dsh.followup_revoked", record)
	})
}

func (s *Service) ClaimDSHFollowup(ctx context.Context, a Actor, key, runID string, in domain.DSHFollowupClaim) (domain.DSHFollowupDelivery, error) {
	if a.Role != "node" {
		return domain.DSHFollowupDelivery{}, domain.Fail("forbidden", "需要原配对 Runner")
	}
	var record domain.DSHResumeAuthorization
	var text string
	check := func(tx *store.Tx) error {
		var err error
		record, err = scopedDSHResume(tx, a, runID)
		if err != nil {
			return err
		}
		expected := domain.DSHFollowupAuthorized
		if in.PrepareOnly {
			expected = domain.DSHFollowupPrepareRequested
			if err := requireDSHPreparation(tx, a.NodeID); err != nil {
				return err
			}
			if s.Now().UnixMilli() >= record.Followup.ExpiresAtMS {
				return domain.Fail("conflict", "第二问准备时限已届满")
			}
		}
		if in.Evidence != record.Evidence || record.Followup.State != expected ||
			in.ConfirmationID != record.Followup.ID || in.InputSHA256 != record.Followup.InputSHA256 {
			return domain.Fail("conflict", "需要同一输入、原 Runner 证据及未领取的独立第二问授权")
		}
		return checkDSHFollowupResources(tx, record)
	}
	_, err := s.mutateWithCheck(ctx, a, key, "dsh.followup_claim."+runID, in, check, func(tx *store.Tx) (any, error) {
		if err := tx.Get(dshFollowupInputKind, in.ConfirmationID, &text); err != nil {
			return nil, err
		}
		if Hash(text) != in.InputSHA256 {
			return nil, domain.Fail("conflict", "第二问正文与授权摘要不符")
		}
		if err := tx.Delete(dshFollowupInputKind, in.ConfirmationID); err != nil {
			return nil, err
		}
		if in.PrepareOnly {
			record.Followup.State = domain.DSHFollowupPrepareTaken
			return s.saveDSHFollowup(tx, a, "dsh.followup_preparation_taken", record)
		}
		record.Followup.State = domain.DSHFollowupClaimed
		return s.saveDSHFollowup(tx, a, "dsh.followup_claimed_no_send", record)
	})
	if err != nil {
		return domain.DSHFollowupDelivery{}, err
	}
	return domain.DSHFollowupDelivery{Authorization: record, Input: text}, nil
}

func (s *Service) saveDSHFollowup(tx *store.Tx, a Actor, kind string, record domain.DSHResumeAuthorization) (domain.DSHResumeAuthorization, error) {
	runID := record.Evidence.Scope.RunID
	if record.Followup.ExpiresAtMS != 0 && record.Followup.State != domain.DSHFollowupPrepareRequested {
		if err := tx.Delete(dshPreparationQueue, runID); err != nil {
			return domain.DSHResumeAuthorization{}, err
		}
	}
	if err := tx.Put(dshResumeAuthorizationKind, runID, record); err != nil {
		return domain.DSHResumeAuthorization{}, err
	}
	return record, s.audit(tx, a, kind, runID, record.Followup.ID)
}

// The existing release proof is for generation one. Once its resume is queued
// or taken it cannot attest the current native generation for a second input.
func checkDSHFollowupResources(tx *store.Tx, record domain.DSHResumeAuthorization) error {
	if record.State != domain.DSHResumeAuthorized {
		return domain.Fail("conflict", "需先授权原会话续接，并在领取续接前确认第二问")
	}
	var node domain.Node
	if err := tx.Get("node", record.Evidence.Scope.NodeID, &node); err != nil {
		return err
	}
	if err := requireDSHWorkbenchIdle(tx, node.ID); err != nil {
		return err
	}
	// A resume pilot does not own an active Center Run. Its unresolved
	// native process can still occupy the original Runner.
	pilots, err := store.List[domain.DSHResumeAuthorization](tx, dshResumeAuthorizationKind)
	if err != nil {
		return err
	}
	for _, other := range pilots {
		if other.Evidence.Scope.NodeID == node.ID && (other.State == domain.DSHResumeDispatchPending || other.State == domain.DSHResumeUnknown) {
			return domain.Fail("conflict", "原 Runner 的另一项 DSH 活动尚未确认停止")
		}
	}
	var run domain.Run
	if err := tx.Get("run", record.Evidence.Scope.RunID, &run); err != nil {
		return err
	}
	var task domain.Task
	if err := tx.Get("task", record.TaskID, &task); err != nil {
		return err
	}
	if len(task.AllowedPaths) == 0 {
		return domain.Fail("scope", "原任务缺少已批准的路径范围")
	}
	if err := checkDSHFollowupNode(tx, node, run); err != nil {
		return err
	}
	if err := goalGate(tx, &task, false); err != nil {
		return err
	}
	ready, err := taskResourcesAvailable(tx, task)
	if err != nil {
		return err
	}
	if !ready {
		return domain.Fail("conflict", "任务依赖或独占资源当前不可用")
	}
	grant, progress, err := executionGrant(tx, task, run.Kind)
	if err != nil {
		return err
	}
	if !progress && grant <= 0 {
		return domain.Fail("budget", "当前任务与目标没有可用时间额度")
	}
	return nil
}

func checkDSHFollowupNode(tx *store.Tx, node domain.Node, run domain.Run) error {
	if node.Capacity < 1 || !dshWorkbenchRunner(node) || !available(node.Capabilities, "dsh") {
		return domain.Fail("conflict", "原 Runner 未启用续接试点或无法接收新活动")
	}
	settings, err := automation(tx)
	if err != nil {
		return err
	}
	model, effort, ok := taskExecution(node, run.Tool, settings)
	if !ok || model != run.Model || effort != run.ReasoningEffort {
		return domain.Fail("conflict", "原 Runner 的执行配置已变化")
	}
	return nil
}
