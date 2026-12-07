package app

import (
	"context"
	"encoding/json"
	"errors"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// Release proof covers only this pre-dispatch phase. An ambiguous native
// transition cannot be treated as a zero-use settlement, including on expiry.
func dshReservationUnsent(record domain.DSHResumeAuthorization) bool {
	return (record.Followup.Dispatch.ID == "" || record.Followup.Dispatch.State == domain.DSHDispatchRequested) && record.State == domain.DSHResumeAuthorized && record.Result == (domain.DSHResumeResult{}) &&
		record.Followup.State == domain.DSHFollowupPrepared && record.Followup.ResourceHold.State == domain.DSHResourcesHeld
}

func (s *Service) ReleaseDSHFollowup(ctx context.Context, a Actor, key, runID string, in domain.DSHFollowupResourceRelease) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	var record domain.DSHResumeAuthorization
	check := func(tx *store.Tx) error {
		var err error
		// Withdrawal must remain possible after the node or project is revoked.
		record, err = loadDSHResumeAuthorization(tx, runID)
		if err != nil {
			return err
		}
		f := record.Followup
		if record.Evidence.Scope.RunID != runID || f.ID == "" || f.ID != in.ConfirmationID || f.ResourceHold.ID == "" ||
			f.ResourceHold.ID != in.HoldID || (f.ResourceHold.State != domain.DSHResourcesHeld && f.ResourceHold.State != domain.DSHResourcesCommitted) {
			return domain.Fail("conflict", "需要当前尚未发送的原资源预留")
		}
		return nil
	}
	return s.mutateWithCheck(ctx, a, key, "dsh.followup_release."+runID, in, check, func(tx *store.Tx) (any, error) {
		if d := record.Followup.Dispatch.State; d == domain.DSHDispatchTaken || d == domain.DSHDispatchOpening {
			record.Followup.Dispatch.State = domain.DSHDispatchCancelled
			return s.saveDSHFollowup(tx, a, "dsh.dispatch_withdrawn_after_take", record)
		}
		var slot dshFollowupSlotRecord
		if err := tx.Get(dshFollowupSlot, record.Evidence.Scope.NodeID, &slot); err != nil {
			return nil, err
		}
		return s.returnDSHReservation(tx, a, record, slot, domain.DSHResourcesReleased)
	})
}

// Reconcile each hold independently. A missing resource receipt for one task
// cannot roll back ordinary Run expiry or prevent other nodes returning time.
func (s *Service) ExpireDSHResourceHolds(ctx context.Context) error {
	var slots []dshFollowupSlotRecord
	if err := s.DB.View(ctx, func(tx *store.Tx) error {
		var err error
		slots, err = store.List[dshFollowupSlotRecord](tx, dshFollowupSlot)
		return err
	}); err != nil {
		return err
	}
	var result error
	for _, seen := range slots {
		err := s.DB.Update(ctx, func(tx *store.Tx) error {
			var slot dshFollowupSlotRecord
			err := tx.Get(dshFollowupSlot, seen.NodeID, &slot)
			if errors.Is(err, domain.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			if slot.Hold.ID != seen.Hold.ID {
				return nil
			}
			return s.reconcileDSHResourceHold(tx, slot)
		})
		result = errors.Join(result, err)
	}
	return result
}

func (s *Service) reconcileDSHResourceHold(tx *store.Tx, slot dshFollowupSlotRecord) error {
	record, err := loadDSHResumeAuthorization(tx, slot.RunID)
	if err != nil {
		return err
	}
	if !dshReservationUnsent(record) {
		return nil
	}
	reason := domain.DSHResourcesExpired
	if s.Now().UnixMilli() < slot.Hold.UntilMS {
		// Do not ask for an additional grant: this hold may occupy the
		// last available seconds, slot and exclusive resources itself.
		_, err := scopedDSHResume(tx, Actor{ID: "center", Role: "owner"}, slot.RunID)
		if err == nil {
			err = checkDSHHeldNode(tx, slot)
			if err == nil && record.Followup.Dispatch.State == domain.DSHDispatchRequested {
				_, err = s.currentDispatchSlot(tx, record)
			}
			if err == nil {
				return nil
			}
		}
		var denied *domain.Error
		if err != nil && !errors.Is(err, domain.ErrNotFound) && !errors.As(err, &denied) {
			return err
		}
		reason = domain.DSHResourcesInvalidated
	}
	_, err = s.returnDSHReservation(tx, Actor{ID: "center"}, record, slot, reason)
	return err
}

func (s *Service) returnDSHReservation(tx *store.Tx, a Actor, record domain.DSHResumeAuthorization, slot dshFollowupSlotRecord, state string) (domain.DSHResumeAuthorization, error) {
	f := record.Followup
	if !dshReservationUnsent(record) {
		return record, domain.Fail("conflict", "发送或进程状态尚未确认，保留资源")
	}
	if f.Dispatch.State == domain.DSHDispatchRequested {
		if err := tx.Delete(dshFollowupInputKind, f.Dispatch.ID); err != nil {
			return record, err
		}
		record.Followup.Dispatch.State = domain.DSHDispatchWithdrawn
	}
	return s.settleDSHReservation(tx, a, record, slot, state, 0)
}

func (s *Service) settleDSHReservation(tx *store.Tx, a Actor, record domain.DSHResumeAuthorization, slot dshFollowupSlotRecord, state string, used int64) (domain.DSHResumeAuthorization, error) {
	f := record.Followup
	if used < 0 || used > slot.Hold.Seconds || f.ResourceHold != slot.Hold || f.ID != slot.ConfirmationID || record.TaskID != slot.TaskID ||
		record.Evidence.Scope.RunID != slot.RunID || record.Evidence.Scope.NodeID != slot.NodeID {
		return record, domain.Fail("conflict", "预留身份已变化，保留资源待核对")
	}
	var task domain.Task
	if err := tx.Get("task", slot.TaskID, &task); err != nil {
		return record, err
	}
	for _, id := range slot.HotResources {
		var held string
		if err := tx.Get(dshFollowupHot, id, &held); err != nil {
			return record, err
		}
		if held != slot.Hold.ID {
			return record, domain.Fail("conflict", "独占资源的预留归属已变化")
		}
		if err := tx.Delete(dshFollowupHot, id); err != nil {
			return record, err
		}
	}
	if slot.GoalVersion != 0 {
		var goal domain.PlanningDocument
		if err := tx.Get("planning_document", "current", &goal); err != nil {
			return record, err
		}
		if goal.ReservedSeconds < slot.Hold.Seconds {
			return record, domain.Fail("conflict", "目标预留记账不一致")
		}
		if err := settleGoal(tx, domain.Task{GoalVersion: slot.GoalVersion}, used, slot.Hold.Seconds-used); err != nil {
			return record, err
		}
	}
	if err := adjustDSHReservation(tx, &task, -slot.Hold.Seconds, used); err != nil {
		return record, err
	}
	if err := tx.Delete(dshFollowupSlot, slot.NodeID); err != nil {
		return record, err
	}
	record.Followup.ResourceHold.State = state
	return s.saveDSHFollowup(tx, a, "dsh.followup_resources_"+state, record)
}

func checkDSHHeldNode(tx *store.Tx, slot dshFollowupSlotRecord) error {
	var node domain.Node
	if err := tx.Get("node", slot.NodeID, &node); err != nil {
		return err
	}
	if !supportsDSHPreparation(node) {
		return domain.Fail("conflict", "原 Runner 已退出第二问准备试点")
	}
	var run domain.Run
	if err := tx.Get("run", slot.RunID, &run); err != nil {
		return err
	}
	return checkDSHFollowupNode(tx, node, run)
}
