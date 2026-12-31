//go:build !windows

package agent

import "context"

func probeWindowsLeaderSandbox(context.Context, Request, string) error { return nil }
func probeWindowsExecutionSandbox(context.Context, Request, string) ExecutionPreflight {
	return ExecutionPreflight{Ready: true, TreeStopped: true}
}
