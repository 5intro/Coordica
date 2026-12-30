package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
		err = r.maintenanceReady()
	}
	if err == nil {
		err = req.commit()
	}
	req.result <- err
	return err == nil
}
func (r *Runner) maintenanceReady() error {
	r.mu.Lock()
	defer r.mu.Unlock()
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
	for _, name := range []string{"claim.json", DSHWorkbenchResumeMarker} {
		if _, e := os.Lstat(filepath.Join(r.config.DataDir, name)); !errors.Is(e, os.ErrNotExist) {
			return errors.New("Runner has an unresolved claim or native process receipt")
		}
	}
	return nil
}
