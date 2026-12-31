package domain

import "regexp"

// LocalDSHCLIStatus is restricted to the paired Runner's loopback console.
// The Center capability record exposes only enumerated source and code.
type LocalDSHCLIStatus struct {
	Override     string `json:"override"`
	ResolvedPath string `json:"resolved_path"`
	Source       string `json:"source"`
	Code         string `json:"code"`
	Status       string `json:"status"`
	CanConfigure bool   `json:"can_configure"`
}
type LocalDSHCLIRequest struct {
	Executable string `json:"executable"`
}

func validDSHDiscovery(source, code string) bool {
	switch source {
	case "", "explicit", "path", "desktop":
	default:
		return false
	}
	switch code {
	case "", "ready", "entry_not_found", "explicit_unavailable", "path_unsupported", "version_failed", "acp_handshake_failed", "acp_catalog_failed", "startup_environment_stale", "probe_stop_unknown", "probe_guard_failed":
		return true
	}
	return false
}

var dshVersionPattern = regexp.MustCompile(`^[vV]?[0-9]{1,8}\.[0-9]{1,8}(\.[0-9]{1,8})?([-+][a-zA-Z0-9.-]{1,40})?$`)

func validateDSHReport(c Capability) bool {
	if c.Tool != "dsh" || !validDSHDiscovery(c.ExecutableSource, c.DiscoveryCode) {
		return false
	}
	if c.Detail != "" && c.Detail != c.DiscoveryCode {
		return false
	}
	if c.Version != "" && !dshVersionPattern.MatchString(c.Version) {
		return false
	}
	ready := c.DiscoveryCode == "ready" || c.DiscoveryCode == "startup_environment_stale"
	return (!c.Available || ready && c.ExecutableSource != "") && (!c.Structured || c.Available)
}
