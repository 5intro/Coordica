//go:build !windows

package agent

import "context"

func queryWindowsCodexPackages(context.Context) codexPackageObservation {
	return codexPackageObservation{code: "path_unsupported"}
}
func (r *Registry) resolveWindowsCodex(ctx context.Context, def Definition, explicit string, fresh bool) LocalExecutableResolution {
	return resolveLocalExecutable(def, explicit)
}
func windowsCodexPackagePath(string) (string, bool) { return "", false }
