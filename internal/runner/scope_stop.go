package runner

import (
	"context"
	"errors"
	"os"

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
	if remote.ID != a.Run.ID || remote.Generation != a.Run.Generation || remote.NodeID != a.Run.NodeID || remote.Base != a.Run.Base || remote.TaskID != a.Run.TaskID || remote.AuthorizationVersion != a.Run.AuthorizationVersion {
		return errors.New("original stopped scope Run readback mismatch")
	}
	if !remote.ScopePreservationRequired {
		return nil
	}
	receipt, err := r.preserveScope(ctx, *record)
	if err != nil {
		// The original workspace is retained; do not invent a preservation or
		// claim process stop if a later managed Git tree has an unknown outcome.
		if errors.Is(err, process.ErrTreeNotStopped) {
			record.ScopePreservationBlocked = true
			record.PID = 0
			if saveErr := writePrivateJSON(r.spoolPath(a.Run.ID), *record); saveErr != nil {
				return saveErr
			}
			return err
		}
		return errors.New("原工作区保留；范围差异保全尚未完成，等待核对")
	} else {
		if record.ScopeHandoffVersion == 1 && !record.CompletionAttempted {
			req.ScopePreservation = receipt
		} else {
			record.LateScopePreservation = receipt
		}
	}
	return writePrivateJSON(r.spoolPath(a.Run.ID), *record)
}
