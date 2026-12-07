package app

import (
	"context"
	"encoding/json"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// Read/write evidence is accepted after a project pause or deadline. It
// cannot authorize new work. Revoked nodes cannot report on the old pairing.
func (s *Service) SettleDSHDispatch(ctx context.Context, a Actor, key, runID string, in domain.DSHDispatchReport) (json.RawMessage, error) {
	var record domain.DSHResumeAuthorization
	check := func(tx *store.Tx) error {
		node, err := nodeConsoleActor(tx, a)
		if err != nil {
			return err
		}
		record, err = loadDSHResumeAuthorization(tx, runID)
		if err != nil {
			return err
		}
		if node.ID != record.Evidence.Scope.NodeID || record.Evidence.Scope.RunID != runID {
			return domain.ErrNotFound
		}
		ref, d, report := in.Command.Claim, record.Followup.Dispatch, in.Receipt
		if ref.DispatchID == "" || ref != record.DispatchClaim() || in.Command.OpenCommandID != d.OpenCommandID {
			return domain.Fail("conflict", "回执与原发送命令不符")
		}
		if (d.State == domain.DSHDispatchSettled || d.State == domain.DSHDispatchUnknown) && d.Receipt == report {
			return nil
		}
		switch report.Status {
		case "unknown":
			if (d.State == domain.DSHDispatchTaken || d.State == domain.DSHDispatchOpening || d.State == domain.DSHDispatchSending || d.State == domain.DSHDispatchCancelled) && report == (domain.DSHFollowupTerminal{Status: "unknown"}) {
				return nil
			}
		case "completed", "failed", "interrupted", "rejected":
			if d.State == domain.DSHDispatchSending && dshScopedSelector(d.OpenCommandID, "command_") && dshScopedSelector(report.ReleaseID, "command_") &&
				report.ReleaseID != d.OpenCommandID && report.NativeRequestID >= 3 && report.NativeRequestID <= (1<<53)-1 && report.UsedSeconds >= 1 && report.UsedSeconds <= record.Followup.ResourceHold.Seconds &&
				(report.Status == "completed" && validDSHProofDigest(report.OutputSHA256) || report.Status != "completed" && report.OutputSHA256 == "") {
				return checkDSHReportAssignment(tx, record)
			}
		}
		return domain.Fail("conflict", "需要对应原生命令的终态、用时和关闭回执")
	}
	return s.mutateWithCheck(ctx, a, key, "dsh.dispatch_result."+runID, in, check, func(tx *store.Tx) (any, error) {
		d := &record.Followup.Dispatch
		if d.State == domain.DSHDispatchSettled || d.State == domain.DSHDispatchUnknown {
			return record, nil
		}
		d.Receipt = in.Receipt
		if in.Receipt.Status == "unknown" {
			d.State = domain.DSHDispatchUnknown
			record.State = domain.DSHResumeUnknown
			record.Result = domain.DSHResumeResult{State: record.State, CommandID: d.OpenCommandID}
			return s.saveDSHFollowup(tx, a, "dsh.dispatch_unknown", record)
		}
		var slot dshFollowupSlotRecord
		if err := tx.Get(dshFollowupSlot, a.NodeID, &slot); err != nil {
			return nil, err
		}
		elapsedMS := s.Now().UnixMilli() - d.TakenAtMS
		if d.TakenAtMS <= 0 || elapsedMS < 0 {
			return nil, domain.Fail("conflict", "缺少单调一致的领取与结算时间")
		}
		d.ChargedSeconds = min(slot.Hold.Seconds, max(in.Receipt.UsedSeconds, (elapsedMS+999)/1000))
		d.State = domain.DSHDispatchSettled
		record.State = domain.DSHResumeConfirmed
		record.Result = domain.DSHResumeResult{State: record.State, CommandID: d.OpenCommandID, ReleaseID: in.Receipt.ReleaseID}
		return s.settleDSHReservation(tx, a, record, slot, domain.DSHResourcesSettled, d.ChargedSeconds)
	})
}

// The paired node may have read the authorization just before reassignment.
// Check historical receipt ownership in the accounting transaction. Pausing
// the project or reaching the hold deadline does not change this ownership.
func checkDSHReportAssignment(tx *store.Tx, record domain.DSHResumeAuthorization) error {
	scope := record.Evidence.Scope
	link, err := getDSHBindingLink(tx, scope.RunID)
	if err != nil {
		return err
	}
	var task domain.Task
	var run domain.Run
	if err = tx.Get("task", record.TaskID, &task); err != nil {
		return err
	}
	if err = tx.Get("run", scope.RunID, &run); err != nil {
		return err
	}
	if link.TaskID != record.TaskID || link.Correction != nil || link.Status != domain.DSHBindingLinkPending ||
		!dshResumeEvidenceMatches(record.Evidence, link, Hash(run.SessionID)) ||
		run.ID != scope.RunID || run.TaskID != record.TaskID || run.NodeID != scope.NodeID ||
		run.SessionID == "" || run.Generation != scope.RunGeneration || run.State != "stopped" || !run.Quiescent ||
		run.Kind != "implement" || run.Tool != "dsh" || run.FinishedAt == nil ||
		task.Generation != run.Generation || (task.CurrentRunID != "" && task.CurrentRunID != run.ID) {
		return domain.Fail("conflict", "原任务、会话或停止回执的归属已变化，保留预留")
	}
	return nil
}
