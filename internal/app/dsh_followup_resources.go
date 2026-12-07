package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// A preparation never owns a native process. A separate Owner decision takes
// one slot and a second, independent set of hot-resource locks. Existing locks
// held by the task across its first stop retain their own release lifecycle.
const dshFollowupSlot = "dsh_followup_resource_slot"
const dshFollowupHot = "dsh_followup_resource_lock"

type dshFollowupSlotRecord struct {
	Hold           domain.DSHFollowupResourceHold
	ConfirmationID string
	TaskID         string
	RunID          string
	NodeID         string
	GoalVersion    int64
	HotResources   []string
}

func hasDSHReservation(tx *store.Tx, kind, id string) (bool, error) {
	var raw json.RawMessage
	err := tx.Get(kind, id, &raw)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func requireFreeDSHSlot(tx *store.Tx, nodeID string) error {
	held, err := hasDSHReservation(tx, dshFollowupSlot, nodeID)
	if err != nil {
		return err
	}
	if held {
		return domain.Fail("conflict", "原 Runner 已为第二问预留执行槽位")
	}
	return nil
}

func (s *Service) ReserveDSHFollowup(ctx context.Context, a Actor, key, runID string, in domain.DSHFollowupResourceRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if in.Seconds < 1 || in.Seconds > domain.MaxDSHFollowupSeconds {
		return nil, domain.Fail("invalid_input", "请输入 1 至 60 秒的预留额度")
	}
	var record domain.DSHResumeAuthorization
	check := func(tx *store.Tx) error {
		var err error
		record, err = scopedDSHResume(tx, a, runID)
		if err != nil {
			return err
		}
		f := record.Followup
		if f.State != domain.DSHFollowupPrepared || f.ID != in.ConfirmationID || f.InputSHA256 != in.InputSHA256 || f.ResourceHold.ID != "" ||
			s.Now().UnixMilli() >= f.ExpiresAtMS {
			return domain.Fail("conflict", "需要仍在时限内的原 Runner 准备回执；预留不能重复")
		}
		if err := requireDSHPreparation(tx, record.Evidence.Scope.NodeID); err != nil {
			return err
		}
		return checkDSHFollowupResources(tx, record)
	}
	return s.mutateWithCheck(ctx, a, key, "dsh.followup_reserve."+runID, in, check, func(tx *store.Tx) (any, error) {
		var task domain.Task
		if err := tx.Get("task", record.TaskID, &task); err != nil {
			return nil, err
		}
		grant, progress, err := executionGrant(tx, task, "implement")
		if err != nil {
			return nil, err
		}
		if (!progress && in.Seconds > grant) || (task.MaxRunSeconds > 0 && in.Seconds > task.MaxRunSeconds) {
			return nil, domain.Fail("budget", "原任务或目标的可用额度不足以预留所选秒数")
		}
		now := s.Now().UnixMilli()
		if now >= record.Followup.ExpiresAtMS {
			return nil, domain.Fail("conflict", "原准备时限已届满")
		}
		hold := domain.DSHFollowupResourceHold{ID: ID("dsh_hold_"), State: domain.DSHResourcesHeld, Seconds: in.Seconds, UntilMS: min(now+in.Seconds*1000, record.Followup.ExpiresAtMS)}
		slot := dshFollowupSlotRecord{Hold: hold, ConfirmationID: record.Followup.ID, TaskID: task.ID, RunID: runID, NodeID: record.Evidence.Scope.NodeID,
			GoalVersion: task.GoalVersion, HotResources: slices.Compact(slices.Sorted(slices.Values(task.HotResources)))}
		if err := tx.Put(dshFollowupSlot, slot.NodeID, slot); err != nil {
			return nil, err
		}
		for _, id := range slot.HotResources {
			if err := tx.Put(dshFollowupHot, id, hold.ID); err != nil {
				return nil, err
			}
		}
		if err := reserveGoal(tx, task, hold.Seconds); err != nil {
			return nil, err
		}
		if err := adjustDSHReservation(tx, &task, hold.Seconds, 0); err != nil {
			return nil, err
		}
		record.Followup.ResourceHold = hold
		return s.saveDSHFollowup(tx, a, "dsh.followup_resources_reserved", record)
	})
}

// This counter-only hold uses its own one-shot version (HoldID). Keeping the
// Task and Run versions intact preserves the original Runner's release proof.
// Task edit operations read the current counters within the same store lock.
func adjustDSHReservation(tx *store.Tx, task *domain.Task, delta, used int64) error {
	p, err := getProject(tx)
	if err != nil {
		return err
	}
	if task.ReservedSeconds+delta < 0 || p.ReservedSeconds+delta < 0 {
		return domain.Fail("conflict", "预留记账不一致")
	}
	task.UsedSeconds += used
	p.UsedSeconds += used
	task.ReservedSeconds += delta
	p.ReservedSeconds += delta
	p.Version++
	if err := tx.Put("task", task.ID, *task); err != nil {
		return err
	}
	return tx.Put("project", p.ID, p)
}
