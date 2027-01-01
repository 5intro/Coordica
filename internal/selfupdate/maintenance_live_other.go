//go:build !windows

package selfupdate

import (
	"context"
	"errors"
	"net"
)

type liveProcessProof struct {
	childPID, parentPID uint32
	supervisor          LegacySupervisor
	supervisorBinding   string
}

func (p *liveProcessProof) close()                            {}
func (p *liveProcessProof) waitStopped(context.Context) error { return errors.New("Windows only") }
func verifyLiveProcesses(string, string, []string, childReceipt) (*liveProcessProof, error) {
	return nil, errors.New("Windows only")
}
func exactLiveConnection(net.Conn, uint32) error { return errors.New("Windows only") }
