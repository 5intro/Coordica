package domain

import "time"

// RuntimeIdentityHeader negotiates supplemental telemetry without changing the
// strict legacy presence response body or the persisted claim digest.
const RuntimeIdentityHeader = "X-Coordica-Runtime-Identity"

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
	Identity NodeRuntimeIdentity  `json:"identity"`
	Formal   []NodeFormalEvidence `json:"formal,omitempty"`
	Manifest string               `json:"manifest,omitempty"`
}
