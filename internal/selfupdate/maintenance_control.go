package selfupdate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Never infer a reused or missing process identity from a PID alone. Any live
// recorded PID or immediate descendant, even if now unrelated, blocks.
func verifyMaintenanceProcesses(all []maintenanceProcess, targetBase string, selfPID uint32, oldPIDs []int) error {
	ids := map[uint32]bool{}
	for _, pid := range oldPIDs {
		if pid <= 0 {
			return errors.New("invalid old child process identity")
		}
		ids[uint32(pid)] = true
	}
	for _, p := range all {
		if ids[p.pid] || ids[p.parent] {
			return errors.New("old child process identity or descendant still present or ambiguous")
		}
		if p.pid != selfPID && strings.EqualFold(p.name, targetBase) {
			return errors.New("a matching old executable name is still running or ambiguous")
		}
	}
	return nil
}

// Validate the latest matching old supervisor child receipt, rooted directly
// in the dedicated installation parent. Receipt identity cannot be supplied
// by a browser or interpreted as process-stop proof.
func findMaintenanceReceipt(target string, source Build) (childReceipt, error) {
	var selected childReceipt
	parent := filepath.Dir(target)
	roots, e := os.ReadDir(parent)
	if e != nil {
		return selected, errors.New("cannot inspect dedicated supervisor receipts")
	}
	var latest time.Time
	scanned := 0
	for _, root := range roots {
		if !strings.HasPrefix(root.Name(), ".coordica-supervision-") {
			continue
		}
		scanned++
		if scanned > 128 || !root.IsDir() || root.Type()&os.ModeSymlink != 0 {
			return selected, errors.New("supervisor receipt directory ambiguous")
		}
		dir := filepath.Join(parent, root.Name())
		children, e := os.ReadDir(dir)
		if e != nil {
			return selected, errors.New("cannot inspect original supervisor child")
		}
		for _, child := range children {
			if !strings.HasPrefix(child.Name(), "child-") {
				continue
			}
			scanned++
			if scanned > 512 || !child.IsDir() || child.Type()&os.ModeSymlink != 0 {
				return selected, errors.New("supervisor child receipt directory ambiguous")
			}
			path := filepath.Join(dir, child.Name())
			var ready, started, active childReceipt
			if e = readControl(path, "ready.json", &ready); e != nil {
				// A newer incomplete child receipt cannot be interpreted as stopped.
				info, statErr := child.Info()
				if statErr != nil {
					return selected, errors.New("supervisor child receipt unreadable")
				}
				if latest.IsZero() || info.ModTime().After(latest) {
					latest = info.ModTime()
					selected = childReceipt{}
				}
				continue
			}
			if !equalBuild(ready.Build, source) {
				continue
			}
			info, e := os.Lstat(filepath.Join(path, "ready.json"))
			if e != nil {
				return selected, errors.New("supervisor receipt unreadable")
			}
			at := info.ModTime()
			if at.Before(latest) {
				continue
			}
			if at.Equal(latest) && selected.PID != 0 {
				return selected, errors.New("latest supervisor receipt ambiguous")
			}
			latest = at
			selected = childReceipt{}
			if readControl(path, "started.json", &started) != nil || readControl(path, "active.json", &active) != nil || !digestRE.MatchString(ready.Nonce) || ready.PID <= 0 || started.Nonce != ready.Nonce || active.Nonce != ready.Nonce || started.PID != ready.PID || active.PID != ready.PID || !equalBuild(started.Build, ready.Build) || !equalBuild(active.Build, ready.Build) {
				continue
			}
			if _, e = os.Lstat(filepath.Join(path, "install.json")); !errors.Is(e, os.ErrNotExist) {
				// A recorded installation handoff needs its prior supervisor to reconcile.
				continue
			}
			selected = ready
		}
	}
	if selected.PID <= 0 {
		return selected, errors.New("latest old supervised startup receipt missing or unsettled")
	}
	return selected, nil
}
