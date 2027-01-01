//go:build !windows

package selfupdate

import "errors"

type maintenanceProcess struct {
	pid, parent uint32
	name        string
}

func stoppedProcessInventory(string, []int) error {
	return errors.New("offline maintenance process proof is Windows-only")
}
