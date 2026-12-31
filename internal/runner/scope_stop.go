package runner

import (
	"context"
	"errors"
	"os"
	"reflect"

	"coordica/internal/domain"
	"coordica/internal/process"
)

// MCP can request scope while the native harness still runs. At durable
// completion delivery (including reconnect), read the exact Run's explicit
// server flag. Preserve only after the original process tree is confirmed
// stopped, before any completion acknowledgement can retire its spool.
func (r *Runner) prepareStoppedScope(ctx context.Context, record *spool) error {
	if record.ScopePreservationBlocked {
		return errors.New("原范围保全 Git 进程停止状态未知，等待人工核对")
	}
	req := record.Request
	a := record.Assignment
	if req == nil || req.Status != "stopped" || !req.Quiescent || req.ScopePreservation != nil || record.LateScopePreservation != nil || a.Run.Kind != "implement" || record.Intent != nil {
		return nil
	}
	if _, err := os.Stat(record.WorkDir); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	var remote domain.Run
	if _, err := r.json(ctx, "GET", "/api/v1/runs/"+a.Run.ID, "", nil, &remote); err != nil {
		return err
	}
	receipt, err := r.captureStoppedScope(ctx, record, remote)
	if err != nil || receipt == nil {
		return err
	}
	if record.ScopeHandoffVersion == 1 && !record.CompletionAttempted {
		req.ScopePreservation = receipt
	} else {
		record.LateScopePreservation = receipt
	}
	return writePrivateJSON(r.spoolPath(a.Run.ID), *record)
}

func (r *Runner) captureStoppedScope(ctx context.Context, record *spool, remote domain.Run) (*domain.ScopePreservationReceipt, error) {
	a := record.Assignment
	if remote.ID != a.Run.ID || remote.Generation != a.Run.Generation || remote.NodeID != a.Run.NodeID || remote.Base != a.Run.Base || remote.TaskID != a.Run.TaskID || remote.AuthorizationVersion != a.Run.AuthorizationVersion {
		return nil, errors.New("original stopped scope Run readback mismatch")
	}
	if !remote.ScopePreservationRequired {
		return nil, nil
	}
	receipt, err := r.preserveScope(ctx, *record)
	if err != nil {
		// The original workspace is retained; do not invent a preservation or
		// claim process stop if a later managed Git tree has an unknown outcome.
		if errors.Is(err, process.ErrTreeNotStopped) {
			record.ScopePreservationBlocked = true
			record.PID = 0
			if saveErr := writePrivateJSON(r.spoolPath(a.Run.ID), *record); saveErr != nil {
				return nil, saveErr
			}
			return nil, err
		}
		return nil, errors.New("原工作区保留；范围差异保全尚未完成，等待核对")
	}
	return receipt, nil
}

// A lost Run may have been confirmed stopped by the Owner while this
// Runner was offline. Attach only the missing receipt, never a second
// completion. The original spool stays pending until acknowledgement.
func (r *Runner) preserveConfirmedScope(ctx context.Context, remote domain.Run) error {
	var record spool
	if err := readJSON(r.spoolPath(remote.ID), &record); err != nil {
		return err
	}
	if record.ScopePreservationBlocked || record.Assignment.Run.Kind != "implement" || remote.State != "stopped" || !remote.Quiescent {
		return errors.New("scope preservation requires a confirmed implementation stop")
	}
	receipt, err := r.captureStoppedScope(ctx, &record, remote)
	if err != nil {
		return err
	}
	return r.attachScopePreservation(ctx, record.Assignment.Run, remote, receipt)
}

func (r *Runner) attachScopePreservation(ctx context.Context, run, remote domain.Run, receipt *domain.ScopePreservationReceipt) error {
	if receipt == nil || !remote.ScopePreservationRequired || reflect.DeepEqual(remote.ScopePreservation, receipt) {
		return nil
	}
	var attached domain.Run
	if _, err := r.json(ctx, "POST", "/api/v1/runs/"+run.ID+"/scope-preservation", "scope-preservation-v1-"+receipt.ManifestSHA256, receipt, &attached); err != nil {
		return err
	}
	if attached.ID != run.ID || attached.Generation != run.Generation || attached.NodeID != run.NodeID || attached.Base != run.Base ||
		attached.TaskID != run.TaskID || attached.AuthorizationVersion != run.AuthorizationVersion || !reflect.DeepEqual(attached.ScopePreservation, receipt) {
		return errors.New("scope preservation acknowledgement mismatch")
	}
	return nil
}
