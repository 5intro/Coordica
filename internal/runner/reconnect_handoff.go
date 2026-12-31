package runner

import (
	"os"
	"path/filepath"
)

// A prior inactive Run with a durable but unacknowledged completion or intent
// must reconcile before new work is claimed, even when its process is known
// stopped and the current presence request succeeds.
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
		if !r.active[record.Assignment.Run.ID] && !record.Acknowledged && (record.Request != nil || record.Intent != nil) {
			return true, nil
		}
	}
	return false, nil
}
