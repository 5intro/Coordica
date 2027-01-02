package domain

import "time"

// RuntimeIdentityHeader negotiates supplemental telemetry without changing the
// strict legacy presence response body or the persisted claim digest.
const RuntimeIdentityHeader = "X-Coordica-Runtime-Identity"
const CodexDiagnosticsHeader = "X-Coordica-Codex-Diagnostics"

// The remote node reports its own executable hash. Signature matching is
// independently derived by Center from a maintainer-signed public manifest,
// not proof of the remote machine's integrity.
type NodeRuntimeIdentity struct {
	Tag            string    `json:"tag,omitempty"`
	Commit         string    `json:"commit,omitempty"`
	Platform       string    `json:"platform"`
	SHA256         string    `json:"sha256,omitempty"`
	Size           int64     `json:"size,omitempty"`
	Clean          bool      `json:"clean"`
	SignatureMatch string    `json:"signature_match"`
	ObservedAt     time.Time `json:"observed_at"`
}

type NodeFormalEvidence struct {
	Role                string `json:"role"`
	State               string `json:"state"`
	Code                string `json:"code,omitempty"`
	ApprovalObservation string `json:"approval_observation,omitempty"`
}
type NodeRuntimeReport struct {
	Identity         NodeRuntimeIdentity   `json:"identity"`
	Formal           []NodeFormalEvidence  `json:"formal,omitempty"`
	FormalHistory    []NodeFormalHistory   `json:"formal_history,omitempty"`
	Manifest         string                `json:"manifest,omitempty"`
	CodexDiagnostics *NodeCodexDiagnostics `json:"codex_diagnostics,omitempty"`
}

// Historical observation only. Never substitutes for a current role proof,
// a valid claim, a stopped process or a business verification.
type NodeCodexDiagnostics struct {
	Source          string                 `json:"source,omitempty"`
	CLI             string                 `json:"cli,omitempty"`
	DesktopVersion  string                 `json:"desktop_version,omitempty"`
	DiscoveryCode   string                 `json:"discovery_code,omitempty"`
	LastDiscoveryAt *time.Time             `json:"last_discovery_at,omitempty"`
	Roles           []NodeCodexRoleHistory `json:"roles,omitempty"`
}
type NodeCodexRoleHistory struct {
	Role                    string     `json:"role"`
	LastCommandSuccessAt    *time.Time `json:"last_command_success_at,omitempty"`
	LastDiagnosticSuccessAt *time.Time `json:"last_diagnostic_success_at,omitempty"`
}

func SafeCodexSource(source string) string {
	switch source {
	case "appx_store", "signed_path", "explicit", "path", "desktop":
		return source
	}
	return ""
}
func SafeCodexDiscoveryCode(code string) string {
	switch code {
	case "ready", "entry_not_found", "explicit_unavailable", "script_target_unavailable", "package_query_failed", "package_identity_unverified", "package_identity_ambiguous", "package_target_unavailable", "codex_source_unverified", "version_failed", "path_unsupported":
		return code
	}
	return ""
}
