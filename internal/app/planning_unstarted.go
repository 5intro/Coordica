package app

import (
	"context"
	"errors"
	"os"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// Reservation atomically changes queued -> running and records the grant,
// lease, deadline and start time before any executable is launched. A queued
// event with none of those or any process/result evidence can be settled in
// the same transaction as rejection: no process was started and no budget
// was reserved. Do not infer stop from PID disappearance or an error alone.
func planningHasNoExecution(r domain.PlanningRun) bool {
	return r.GrantSeconds == 0 && r.ElapsedSeconds == 0 &&
		r.StartedAt.IsZero() && r.Deadline.IsZero() && r.LeaseUntil.IsZero() &&
		r.ProcessID == 0 && r.WorkingDirectory == "" && r.SessionID == "" &&
		r.PendingResult == nil && r.RequirementResult == nil && r.FailureResult == nil &&
		len(r.TaskIDs) == 0 && len(r.TaskMapping) == 0
}

func settleQueuedWithoutLaunch(r *domain.PlanningRun) {
	if r.State == "queued" && planningHasNoExecution(*r) {
		r.Settled, r.TreeStopped = true, true
	}
}

// Older continuous admission wrote stale at version 2 before reservation,
// leaving both stop flags unset. It can never retry under the same event ID;
// a reserved/started attempt always has a nonzero grant and timestamp and
// advances its version before settlement. Recover only that precise shape.
func legacyUnsettledContinuousRejection(r domain.PlanningRun) bool {
	b := r.ContinuousPlanning
	return r.Purpose == continuousPlanningPurpose && b != nil &&
		r.ID == continuousPlanningRunID(b.WorkShareID, b.AuthorizationVersion, b.RequirementID) &&
		r.State == "stale" && r.Version == 2 && r.Generation == 1 && r.Attempt == 0 &&
		r.MaxRetries == 0 && r.ExecutionAdapter == "" && r.ApprovalPolicyDigest == "" && !r.Settled && !r.TreeStopped &&
		planningHasNoExecution(r)
}

func (w *PlanningWorker) recoverUnstartedContinuousRejection(ctx context.Context, observed domain.PlanningRun) error {
	return w.Service.DB.Update(ctx, func(tx *store.Tx) error {
		var r domain.PlanningRun
		if err := tx.Get("planning_run", observed.ID, &r); err != nil {
			return err
		}
		if r.Version != observed.Version || r.Generation != observed.Generation || !legacyUnsettledContinuousRejection(r) {
			return nil
		}
		// A contradictory durable outcome must not be mistaken for proof of
		// no launch. Only absence is compatible with this exact old shape.
		_, err := os.Lstat(w.receipt(r.ID))
		if err == nil {
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			// Unreadable evidence is not absence. Preserve the barrier and
			// let normal startup expose the unresolved history.
			return nil
		}
		r.Settled, r.TreeStopped = true, true
		r.Version++
		if err = tx.Put("planning_run", r.ID, r); err != nil {
			return err
		}
		return w.Service.audit(tx, Actor{ID: "center"}, "planning.unstarted_reconciled", r.ID, "continuous event rejected before reservation; no launch or budget reservation")
	})
}
