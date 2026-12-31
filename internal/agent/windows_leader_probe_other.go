//go:build !windows

package agent

import "context"

func probeWindowsLeaderSandbox(context.Context, Request, string) error { return nil }
