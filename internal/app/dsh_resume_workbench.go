package app

import (
	"context"
	"encoding/json"
	"errors"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// RequestDSHResumeExecution queues one existing, exact Owner authorization.
// The original opted-in Runner must still take the independent execution claim.
func (s *Service) RequestDSHResumeExecution(ctx context.Context, a Actor, key, runID string,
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
			(record.State != domain.DSHResumeAuthorized && record.State != domain.DSHResumeRequested) {
			return domain.Fail("conflict", "需要未领取的原 DSH 续接授权及准确映射版本")
		}
		if err := requireFreeDSHSlot(tx, record.Evidence.Scope.NodeID); err != nil {
			return err
		}
		return requireDSHWorkbenchRunner(tx, record.Evidence.Scope.NodeID)
	}
	return s.mutateWithCheck(ctx, a, key, "dsh.resume_requested."+runID, decision, check, func(tx *store.Tx) (any, error) {
		if record.State == domain.DSHResumeRequested {
			return record, nil
		}
		record.State, record.Workbench = domain.DSHResumeRequested, true
		return s.saveDSHResume(tx, a, "dsh.resume_requested", record)
	})
}

// NextDSHResumeRequest only offers a request to its existing node. A read or
// reconnect cannot take ownership or expose an already-consumed authorization.
func (s *Service) NextDSHResumeRequest(ctx context.Context, a Actor) (*domain.DSHResumeAuthorization, error) {
	var next *domain.DSHResumeAuthorization
	err := s.DB.View(ctx, func(tx *store.Tx) error {
		node, err := nodeConsoleActor(tx, a)
		if err != nil {
			return err
		}
		if !dshWorkbenchRunner(node) {
			return nil
		}
		records, err := store.List[domain.DSHResumeAuthorization](tx, dshResumeAuthorizationKind)
		if err != nil {
			return err
		}
		for _, candidate := range records {
			scope := candidate.Evidence.Scope
			preparing := candidate.State == domain.DSHResumeAuthorized &&
				candidate.Followup.State == domain.DSHFollowupPrepareRequested && s.Now().UnixMilli() < candidate.Followup.ExpiresAtMS &&
				supportsDSHPreparation(node)
			dispatch := candidate.Followup.Dispatch.State == domain.DSHDispatchRequested && supportsDSHDispatch(node)
			if (!preparing && !dispatch && candidate.State != domain.DSHResumeRequested) || scope.NodeID != node.ID {
				continue
			}
			record, err := scopedDSHResume(tx, a, scope.RunID)
			if err == nil && preparing {
				err = checkDSHFollowupResources(tx, record)
			}
			if err == nil && dispatch {
				_, err = s.currentDispatchSlot(tx, record)
			}
			var rejected *domain.Error
			if errors.Is(err, domain.ErrNotFound) || errors.As(err, &rejected) {
				continue
			}
			if err != nil {
				return err
			}
			next = &record
			break
		}
		return nil
	})
	return next, err
}

func requireDSHWorkbenchRunner(tx *store.Tx, id string) error {
	var node domain.Node
	if err := tx.Get("node", id, &node); err != nil {
		return err
	}
	if !dshWorkbenchRunner(node) {
		return domain.Fail("conflict", "原 Runner 未启用工作台续接试点或已停止接收新活动")
	}
	return nil
}

func dshWorkbenchRunner(node domain.Node) bool {
	if !nodeAllows(node, "dsh", "implement") {
		return false
	}
	for _, cap := range node.Capabilities {
		if cap.Tool == "dsh" && cap.Available && cap.DSHWorkbenchResume {
			return true
		}
	}
	return false
}

// The pilot takes an idle node before crossing the one-time execution fence.
func requireDSHWorkbenchIdle(tx *store.Tx, nodeID string) error {
	if err := requireFreeDSHSlot(tx, nodeID); err != nil {
		return err
	}
	return requireIdleDSHProcesses(tx, nodeID)
}

func requireIdleDSHProcesses(tx *store.Tx, nodeID string) error {
	blocked, err := unknownConsultation(tx)
	if err != nil {
		return err
	}
	if blocked {
		return domain.Fail("conflict", "中心咨询活动尚未确认停止")
	}
	runs, err := store.List[domain.Run](tx, "run")
	if err != nil {
		return err
	}
	for _, run := range runs {
		if run.NodeID == nodeID && (active(run) || run.State == "lost" && !run.Quiescent) {
			return domain.Fail("conflict", "原 Runner 尚有其他执行活动")
		}
	}
	return nil
}
