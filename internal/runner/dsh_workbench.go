package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

const DSHWorkbenchResumeMarker = "dsh-workbench-resume.json"

// An unresolved pilot can still own a local process even after restart with
// the pilot disabled. Hold ordinary admission until the original ledger proves
// that no process was started or that its tree stopped.
func (r *Runner) dshWorkbenchBlocksClaim(ctx context.Context, idle bool) bool {
	if r.DSHWorkbenchResume == nil {
		_, err := os.Lstat(filepath.Join(r.config.DataDir, DSHWorkbenchResumeMarker))
		if !errors.Is(err, os.ErrNotExist) {
			r.report("dsh.resume.held", "", "workbench resume requires local stop reconciliation")
			return true
		}
		return false
	}
	if idle {
		// A lost reply may already have assigned the pending ordinary claim.
		_, err := os.Lstat(filepath.Join(r.config.DataDir, "claim.json"))
		idle = errors.Is(err, os.ErrNotExist)
	}
	blocked, err := r.DSHWorkbenchResume(ctx, idle)
	if err != nil {
		r.report("dsh.resume.observed", "", shortDetail(err))
	}
	return blocked
}
