//go:build !windows

package selfupdate

import "errors"

func inspectMaintenanceInventory(string, string, *liveProcessProof, bool, []string) (maintenanceInventory, error) {
	return maintenanceInventory{}, errors.New("offline maintenance process proof is Windows-only")
}
