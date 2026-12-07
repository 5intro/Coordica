package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"coordica/internal/domain"
	"coordica/internal/store"
)

const kindDSHDispatchReport = "runtime.dsh-dispatch-report"

// RecordDSHDispatchResult freezes the original measured usage with the
// terminal and stopped process evidence before any report leaves the Runner.
func (l *Ledger) RecordDSHDispatchResult(ctx context.Context, credential Credential, r domain.DSHResumeAuthorization,
	command domain.DSHDispatchCommand, origin DSHAssignmentOrigin, seconds int64) (domain.DSHDispatchReport, error) {
	report := domain.DSHDispatchReport{Command: command, Receipt: domain.DSHFollowupTerminal{Status: "unknown"}}
	err := l.db.Update(ctx, func(tx *store.Tx) error {
		if _, err := authorize(tx, credential, StartTurn); err != nil {
			return err
		}
		var v DSHAssignedResumeView
		if err := readDSHAssignedResume(tx, credential, r.Evidence.Scope.BindingID, &v); err != nil {
			return err
		}
		if v.Origin != origin {
			return ErrConflict
		}
		terminal, ok := v.dispatchTerminal(r, command, seconds)
		if !ok {
			if v.SavedReport != nil {
				return ErrConflict
			}
			return nil
		}
		report.Receipt = terminal
		if v.SavedReport != nil {
			if *v.SavedReport != report {
				return ErrConflict
			}
			return nil
		}
		return putNew(tx, kindDSHDispatchReport, v.Binding.ID, report)
	})
	return report, err
}

// OriginalDispatchReport only reads the captured report. Neither elapsed
// downtime nor a missing transport response can supply its execution time.
func (v DSHAssignedResumeView) OriginalDispatchReport(r domain.DSHResumeAuthorization) (*domain.DSHDispatchReport, error) {
	if v.SavedReport == nil {
		return nil, nil
	}
	saved := *v.SavedReport
	checked, ok := v.dispatchTerminal(r, saved.Command, saved.Receipt.UsedSeconds)
	if !ok || checked != saved.Receipt {
		return nil, ErrConflict
	}
	return &saved, nil
}

func (v DSHAssignedResumeView) dispatchTerminal(r domain.DSHResumeAuthorization, cmd domain.DSHDispatchCommand, seconds int64) (domain.DSHFollowupTerminal, bool) {
	var result domain.DSHFollowupTerminal
	scope := r.Evidence.Scope
	if v.Dispatch.DispatchID == "" || cmd.Claim != v.Dispatch || v.Dispatch != r.DispatchClaim() ||
		v.Origin.TaskID != r.TaskID || v.Origin.RunID != scope.RunID || v.Origin.NodeID != scope.NodeID ||
		v.Origin.RunGeneration != scope.RunGeneration || v.AuthorizationID != r.ID ||
		v.NativeOutcome != "confirmed" || v.CommandID == "" || v.CommandID != cmd.OpenCommandID ||
		v.ReleaseID == "" || v.Binding.State != "released" || !v.Binding.CleanupStopped ||
		v.Binding.Generation != cmd.Claim.TargetGeneration || len(v.Turns) != 2 ||
		seconds < 1 || seconds > r.Followup.ResourceHold.Seconds || r.Followup.ResourceHold.Seconds > domain.MaxDSHFollowupSeconds {
		return result, false
	}
	turn := v.Turns[1]
	if turn.BindingID != scope.BindingID || turn.NativeID != v.Binding.NativeID || turn.OpenCommandID != cmd.OpenCommandID ||
		turn.ReleaseCommandID != v.ReleaseID || turn.NativeRequestID < 3 || turn.NativeRequestID > (1<<53)-1 ||
		turn.Ordinal != 2 || turn.BindingGeneration != v.Binding.Generation || turn.InputSHA256 != r.Followup.InputSHA256 {
		return result, false
	}
	switch turn.Status {
	case "completed":
		sum := sha256.Sum256([]byte(turn.Text))
		result.OutputSHA256 = hex.EncodeToString(sum[:])
	case "failed", "rejected", "interrupted":
	default:
		return result, false
	}
	result.Status, result.UsedSeconds = turn.Status, seconds
	result.ReleaseID, result.NativeRequestID = v.ReleaseID, int64(turn.NativeRequestID)
	return result, true
}
