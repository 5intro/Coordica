package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"coordica/internal/domain"
	"coordica/internal/nodedelivery"
)

type maintenanceRequest struct {
	ctx    context.Context
	commit func() error
	result chan error
}

// RequestMaintenance asks the original Runner loop to stop admitting work at
// its next serial boundary. It neither cancels running work nor treats an
// elapsed lease or missing heartbeat as stop evidence. Once accepted it
// waits for the exact decision; a timed-out send cannot execute later.
func (r *Runner) RequestMaintenance(ctx context.Context, commit func() error) error {
	if r.maintenance == nil || commit == nil {
		return errors.New("Runner maintenance unavailable")
	}
	req := maintenanceRequest{ctx: ctx, commit: commit, result: make(chan error, 1)}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case r.maintenance <- req:
	}
	return <-req.result
}

// At this point no new claim or recovery/flush call can be in flight on the
// admission loop. The active map and every unresolved spool or claim receipt
// still matter independently; capacity or heartbeat is not proof of quiescence.
func (r *Runner) decideMaintenance(req maintenanceRequest) bool {
	err := req.ctx.Err()
	if err == nil {
		err = r.maintenanceReadyExceptClaim()
		if err == nil {
			err = r.retirePendingClaim(req.ctx)
		}
		if err == nil {
			err = r.maintenanceReady()
		}
	}
	if err == nil {
		err = req.commit()
	}
	req.result <- err
	return err == nil
}
func (r *Runner) maintenanceReady() error {
	if err := r.maintenanceReadyExceptClaim(); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(r.config.DataDir, "claim.json")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("Runner has an unresolved claim receipt")
	}
	return nil
}
func (r *Runner) maintenanceReadyExceptClaim() error {
	if r.dshProbeBlocksAdmission() {
		return errors.New("Runner has an unresolved DSH discovery receipt")
	}
	if r.preflightBlocked() {
		return errors.New("Runner has an unresolved execution preflight stop receipt")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.active) != 0 {
		return errors.New("Runner still owns an active execution")
	}
	pending, err := nodedelivery.PendingReceipts(r.config.DataDir, false)
	if err != nil {
		return err
	}
	if len(pending) != 0 {
		return errors.New("Runner has unreconciled node-delivery receipts")
	}
	uncertain, err := nodedelivery.UncertainLocalTest(r.config.DataDir)
	if err != nil {
		return err
	}
	if uncertain {
		return errors.New("Runner has an unresolved node-delivery local check")
	}
	if len(r.active) != 0 {
		return errors.New("Runner still owns an active execution")
	}
	if r.DSHAssignment != nil || r.DSHWorkbenchResume != nil || r.DSHFollowupExecution {
		return errors.New("DSH pilot is not supported by supervised updates")
	}
	entries, err := os.ReadDir(filepath.Join(r.config.DataDir, "spool"))
	if err != nil || len(entries) != 0 {
		return errors.New("Runner has unreconciled spool records")
	}
	for _, name := range []string{DSHWorkbenchResumeMarker} {
		if _, e := os.Lstat(filepath.Join(r.config.DataDir, name)); !errors.Is(e, os.ErrNotExist) {
			return errors.New("Runner has an unresolved claim or native process receipt")
		}
	}
	return nil
}

// A failed/lost claim response is never interpreted as absence of an
// assignment. Only the Center's atomic exact-key retirement receipt authorizes
// removal; a real assignment or an older Center leaves the file intact.
func (r *Runner) retirePendingClaim(ctx context.Context) error {
	path := filepath.Join(r.config.DataDir, "claim.json")
	var pending claimPending
	err := readJSON(path, &pending)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || pending.Key == "" {
		return errors.New("invalid original pending claim")
	}
	var receipt domain.ClaimRetirement
	if _, err = r.json(ctx, "POST", "/api/v1/runner/claim-retire", pending.Key, pending.Request, &receipt); err != nil {
		return err
	}
	if receipt.Key != pending.Key || receipt.State != "sealed_no_assignment" {
		return errors.New("original claim retirement not confirmed")
	}
	return os.Remove(path)
}

// StoppedMaintenanceReady is for a trusted host that has already joined the
// Runner goroutine. It checks durable records without pretending a stopped
// goroutine proves that its child processes or pending receipts are settled.
// Do not call it while Run is active.
func (r *Runner) StoppedMaintenanceReady() error { return r.maintenanceReady() }
