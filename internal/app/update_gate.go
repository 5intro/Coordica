package app

import (
	"context"
	"errors"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// UpdateReady is a read-only final check made while the local supervisor has
// excluded HTTP and background admissions. Paused does not imply that a Run
// stopped. Unknown terminal receipts, outstanding initialization/planning
// execution and pending publication prevent this conservative first release.
func (s *Service) UpdateReady(ctx context.Context) error {
	return s.DB.View(ctx, func(tx *store.Tx) error {
		if _, err := getProject(tx); err == nil {
			if err = initializationQuiet(tx); err != nil {
				return err
			}
		} else if !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if pending, err := publicationRevocationsPending(tx); err != nil || pending {
			if err != nil {
				return err
			}
			return domain.Fail("busy", "发布对账未完成")
		}
		runs, err := store.List[domain.Run](tx, "run")
		if err != nil {
			return err
		}
		for _, run := range runs {
			switch run.State {
			case "succeeded", "failed", "stopped", "lost":
				if run.Quiescent {
					continue
				}
			}
			return domain.Fail("busy", "仍有执行或缺少停止证据")
		}
		planning, err := store.List[domain.PlanningRun](tx, "planning_run")
		if err != nil {
			return err
		}
		for _, run := range planning {
			if !run.Settled || !run.TreeStopped {
				return domain.Fail("busy", "Leader 尚未确认停止")
			}
		}
		operations, err := store.List[domain.InitializationOperation](tx, "initialization_operation")
		if err != nil {
			return err
		}
		for _, op := range operations {
			if !op.Settled || !op.TreeStopped {
				return domain.Fail("busy", "初始化任务尚未确认停止")
			}
		}
		slots, err := store.List[dshFollowupSlotRecord](tx, dshFollowupSlot)
		if err != nil {
			return err
		}
		// This pilot does not support any recorded DSH resource slot until
		// its native-process semantics are explicitly integrated.
		if len(slots) != 0 {
			return domain.Fail("busy", "含 DSH 跟进执行记录的项目尚不支持在线更新")
		}
		return nil
	})
}
