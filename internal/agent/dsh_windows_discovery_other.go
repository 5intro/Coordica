//go:build !windows

package agent

func resolveWindowsDSH(string) LocalExecutableResolution {
	return resolutionIssue("", "entry_not_found")
}

func resolveWindowsDSHWithCandidates(string, func() []string) LocalExecutableResolution {
	return resolutionIssue("", "entry_not_found")
}
