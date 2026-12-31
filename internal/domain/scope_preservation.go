package domain

import (
	"encoding/hex"
	"strings"
)

type ScopePreservedChange struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	SHA256 string `json:"sha256,omitempty"`
	Size   int64  `json:"size,omitempty"`
}
type ScopePreservationReceipt struct {
	RunID          string                 `json:"run_id"`
	Generation     int64                  `json:"generation"`
	Base           string                 `json:"base"`
	State          string                 `json:"state"`
	ManifestSHA256 string                 `json:"manifest_sha256"`
	Changes        []ScopePreservedChange `json:"changes"`
	OmittedCount   int                    `json:"omitted_count,omitempty"`
	ExistingChecks []CheckResult          `json:"existing_checks,omitempty"`
}

func scopeSHA256(s string) bool {
	if len(s) != 64 || s != strings.ToLower(s) {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// ValidateScopePreservation checks node-submitted metadata against the exact
// original Run. It never grants paths, treats a workspace as a candidate, or
// trusts a node's self-described checks as independent evidence.
func ValidateScopePreservation(p *ScopePreservationReceipt, r Run) error {
	if p == nil {
		return nil
	} // existing mixed-version clients
	if p.RunID != r.ID || p.Generation != r.Generation || p.Base != r.Base ||
		!scopeSHA256(p.ManifestSHA256) || p.OmittedCount < 0 || p.OmittedCount > 20000 || len(p.Changes) > 1000 || len(p.ExistingChecks) > 100 {
		return Fail("invalid_result", "范围保全回执与原执行不符")
	}
	switch p.State {
	case "clean":
		if len(p.Changes) != 0 || p.OmittedCount != 0 {
			return Fail("invalid_result", "无改动保全状态不符")
		}
	case "preserved":
		if len(p.Changes) == 0 || p.OmittedCount != 0 {
			return Fail("invalid_result", "保全状态不符")
		}
	case "partial":
		if p.OmittedCount == 0 {
			return Fail("invalid_result", "部分保全缺少遗漏依据")
		}
	default:
		return Fail("invalid_result", "未知范围保全状态")
	}
	seen := map[string]bool{}
	for _, c := range p.Changes {
		if len(c.Path) == 0 || len(c.Path) > 4096 || strings.ContainsAny(c.Path, "\x00\r\n\\:") || strings.HasPrefix(c.Path, "/") || seen[c.Path] || c.Size < 0 || c.Size > 2<<20 {
			return Fail("invalid_result", "保全路径或长度不符")
		}
		for _, part := range strings.Split(c.Path, "/") {
			if part == "" || part == "." || part == ".." {
				return Fail("invalid_result", "保全路径不合法")
			}
		}
		seen[c.Path] = true
		switch c.Status {
		case "added", "modified":
			if !scopeSHA256(c.SHA256) {
				return Fail("invalid_result", "保全内容摘要不合法")
			}
		case "deleted":
			if c.SHA256 != "" || c.Size != 0 {
				return Fail("invalid_result", "删除保全记录不符")
			}
		default:
			return Fail("invalid_result", "未知保全差异类型")
		}
	}
	// Only already recorded checks may be reflected; do not accept new
	// execution evidence or raw command output from a local preservation step.
	if len(p.ExistingChecks) != len(r.CheckResults) {
		return Fail("invalid_result", "保全检查记录与原执行不符")
	}
	for i, ch := range p.ExistingChecks {
		orig := r.CheckResults[i]
		orig.Output = ""
		if ch != orig {
			return Fail("invalid_result", "保全检查记录与原执行不符")
		}
	}
	return nil
}

// ScopeContinuation is an explicit Owner-approved continuation of a stopped
// Run. A new execution generation is required; a historical lease is never
// renewed. The original node must rehydrate only its checked local evidence.
type ScopeContinuation struct {
	ScopeID                      string                    `json:"scope_id"`
	OriginalRunID                string                    `json:"original_run_id"`
	OriginalGeneration           int64                     `json:"original_generation"`
	Base                         string                    `json:"base"`
	ManifestSHA256               string                    `json:"manifest_sha256"`
	NodeID                       string                    `json:"node_id"`
	OriginalAuthorizationVersion int64                     `json:"original_authorization_version"`
	AuthorizationVersion         int64                     `json:"authorization_version"`
	Preservation                 *ScopePreservationReceipt `json:"preservation"`
}
