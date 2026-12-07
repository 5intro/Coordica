package app

import (
	"context"
	"encoding/json"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func requireDSHResumeQuiescence(tx *store.Tx, taskID, resumeRunID string) error {
	records, err := store.List[domain.DSHResumeAuthorization](tx, dshResumeAuthorizationKind)
	if err != nil {
		return err
	}
	for _, record := range records {
		if (taskID == "" || record.TaskID == taskID) && record.Evidence.Scope.RunID != resumeRunID &&
			(record.State == domain.DSHResumeDispatchPending || record.State == domain.DSHResumeUnknown || record.Followup.ResourceHold.State == domain.DSHResourcesHeld || record.Followup.ResourceHold.State == domain.DSHResourcesCommitted) {
			return domain.Fail("conflict", "原 DSH 续接尚无确认的停止或未发送回执")
		}
	}
	return nil
}

// RecordDSHResumeResult observes only the already consumed authorization. A
// pause may invalidate further execution while still allowing the original
// paired node to report its stop. A revoked node cannot report any result.
func (s *Service) RecordDSHResumeResult(ctx context.Context, a Actor, key, runID string,
	settlement domain.DSHResumeSettlement,
) (json.RawMessage, error) {
	if a.Role != "node" {
		return nil, domain.Fail("forbidden", "需要原配对 Runner")
	}
	if !validDSHResumeResult(settlement.Result) {
		return nil, domain.Fail("invalid_input", "需要原 DSH 续接命令及对应回执")
	}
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
		if record.Evidence.Scope.RunID != runID || node.ID != record.Evidence.Scope.NodeID {
			return domain.ErrNotFound
		}
		if record.ID != settlement.AuthorizationID || (record.State != domain.DSHResumeDispatchPending && record.Result != settlement.Result) {
			return domain.Fail("conflict", "当前 DSH 续接不接受这份回执")
		}
		return nil
	}
	return s.mutateWithCheck(ctx, a, key, "dsh.resume_result."+runID, settlement, check, func(tx *store.Tx) (any, error) {
		if record.State != domain.DSHResumeDispatchPending {
			return record, nil
		}
		record.State, record.Result = settlement.Result.State, settlement.Result
		return s.saveDSHResume(tx, a, "dsh."+record.State, record)
	})
}

func validDSHResumeResult(result domain.DSHResumeResult) bool {
	commandOK := dshScopedSelector(result.CommandID, "command_")
	switch result.State {
	case domain.DSHResumeConfirmed:
		return commandOK && dshScopedSelector(result.ReleaseID, "command_") && result.CommandID != result.ReleaseID
	case domain.DSHResumeNotSent, domain.DSHResumeUnknown:
		return result.ReleaseID == "" && (result.CommandID == "" || commandOK)
	}
	return false
}
