package runner

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"coordica/internal/domain"
)

// Every inactive Run must have an acknowledged handoff before new claims.
// A missing completion can also mean that persisting the handoff failed.
func (r *Runner) hasUnsettledHandoff() (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entries, err := os.ReadDir(filepath.Join(r.config.DataDir, "spool"))
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		var record spool
		if err := readJSON(filepath.Join(r.config.DataDir, "spool", entry.Name()), &record); err != nil {
			return false, err
		}
		if !r.active[record.Assignment.Run.ID] && !record.Acknowledged {
			return true, nil
		}
	}
	return false, nil
}

// Only terminal evidence for this exact assignment can release an
// uncertain local slot. Finish any required preservation before retiring it.
func (r *Runner) reconcileStopConfirmation(ctx context.Context, run domain.Run) (bool, error) {
	if run.ID == "" || run.Generation <= 0 || run.NodeID != r.config.NodeID {
		return false, errors.New("invalid or foreign recovery assignment")
	}
	var remote domain.Run
	if _, err := r.json(ctx, http.MethodGet, "/api/v1/runs/"+run.ID, "", nil, &remote); err != nil {
		return false, err
	}
	if remote.ID != run.ID || remote.Generation != run.Generation || remote.NodeID != run.NodeID || remote.TaskID != run.TaskID {
		return false, errors.New("recovery response names another assignment")
	}
	stopped := remote.Quiescent && (remote.State == "succeeded" || remote.State == "failed" || remote.State == "stopped")
	if stopped && remote.ScopePreservationRequired {
		if err := r.preserveConfirmedScope(ctx, remote); err != nil {
			return false, err
		}
	}
	return stopped, nil
}

// Startup can precede the original Center or relay. Keep the directory
// locked and admission closed while waiting, without retrying denied access.
func (r *Runner) awaitRecoveryRead(ctx context.Context, run domain.Run) (bool, error) {
	for delay := 250 * time.Millisecond; ; delay = min(2*delay, 5*time.Second) {
		probe, cancel := context.WithTimeout(ctx, 5*time.Second)
		stopped, err := r.reconcileStopConfirmation(probe, run)
		cancel()
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err == nil || !retryRecoveryRead(err) {
			return stopped, err
		}
		r.report("recovery.waiting", run.ID, shortDetail(err))
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(delay):
		}
	}
}

func retryRecoveryRead(err error) bool {
	var response *apiError
	if errors.As(err, &response) {
		return response.Status == http.StatusRequestTimeout || response.Status == http.StatusTooManyRequests || response.Status >= 500
	}
	var transport *url.Error
	return errors.As(err, &transport) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.DeadlineExceeded)
}

// A missing PID or a Windows parent exit cannot establish tree quiescence.
// Look for independent Owner confirmation without resending the handoff.
func (r *Runner) refreshStopConfirmations(ctx context.Context, unknown []domain.Run) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, run := range unknown {
		stopped, err := r.reconcileStopConfirmation(ctx, run)
		if err == nil && stopped {
			err = os.Remove(r.spoolPath(run.ID))
			if err == nil {
				r.report("recovery.stop_confirmed", run.ID, "Center confirmed the original Run stopped")
			}
		}
		if err != nil {
			r.report("recovery.unconfirmed", run.ID, shortDetail(err))
		}
	}
}
