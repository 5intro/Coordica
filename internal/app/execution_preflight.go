package app

import (
	"coordica/internal/domain"
	"coordica/internal/store"
	"strings"
	"time"
)

func validPreflightCode(code string) bool {
	switch code {
	case "ready", "windows_sandbox_config", "windows_sandbox_probe_failed", "windows_sandbox_read_failed", "windows_sandbox_write_failed", "windows_sandbox_readonly_violation", "windows_command_denied", "windows_startup_encoding", "windows_network", "windows_execution_unready":
		return true
	default:
		return false
	}
}

func validatePreflights(req domain.ClaimRequest) error {
	if req.ExecutionPreflightVersion == 0 && len(req.ExecutionPreflights) == 0 {
		return nil
	}
	if req.ExecutionPreflightVersion != domain.ExecutionPreflightVersion || len(req.ExecutionPreflights) > 64 {
		return domain.Fail("invalid_input", "预检协议不受支持")
	}
	seen := map[string]bool{}
	for _, r := range req.ExecutionPreflights {
		key := r.Tool + ":" + r.Role
		if seen[key] || domain.ValidateToolID(r.Tool) != nil || (r.Role != "implement" && r.Role != "review" && r.Role != "leader") || !validPreflightCode(r.Code) || r.Ready != (r.Code == "ready") {
			return domain.Fail("invalid_input", "预检证据不合法")
		}
		seen[key] = true
	}
	return nil
}

func requiresPreflight(n domain.Node, tool string) bool {
	platform := strings.ToLower(n.Platform)
	return (platform == "windows" || strings.HasPrefix(platform, "windows/") || strings.HasPrefix(platform, "windows-")) && tool == "codex"
}
func executionPreflightReady(n domain.Node, tool, role string) bool {
	if !requiresPreflight(n, tool) {
		return true
	}
	if n.ExecutionPreflightVersion != domain.ExecutionPreflightVersion {
		return false
	}
	for _, r := range n.ExecutionPreflights {
		if r.Tool == tool && r.Role == role && r.Ready && r.Code == "ready" {
			return true
		}
	}
	return false
}
func validExecutionFailureCode(code string) bool {
	if code == "" {
		return true
	}
	if validPreflightCode(code) && code != "ready" {
		return true
	}
	switch code {
	case "scope_preservation_restore_failed", "environment_unready", "command_denied", "scope_violation", "business_no_change", "execution_failed":
		return true
	}
	return false
}

// Only the Center emits this marker. An actual denied launch supersedes the
// earlier positive disposable check. A cached ready poll already in flight
// must not undo it. The Runner reports a missing role while probing afresh.
const reprobeRequired = "windows_reprobe_required"

func launchEnvironmentFailure(code string) bool {
	return code == "command_denied" || code == "environment_unready" || strings.HasPrefix(code, "windows_")
}

func invalidateLaunchPreflight(tx *store.Tx, n domain.Node, run domain.Run, code string) error {
	if !requiresPreflight(n, run.Tool) || !launchEnvironmentFailure(code) {
		return nil
	}
	for i, r := range n.ExecutionPreflights {
		if r.Tool == run.Tool && r.Role == run.Kind && r.Ready {
			n.ExecutionPreflights[i].Ready = false
			n.ExecutionPreflights[i].Code = reprobeRequired
			return tx.Put("node", n.ID, n)
		}
	}
	return nil
}

func copyPreflightReceipt(n *domain.Node, req domain.ClaimRequest) {
	next := append([]domain.ExecutionPreflightReceipt(nil), req.ExecutionPreflights...)
	for _, old := range n.ExecutionPreflights {
		if old.Code != reprobeRequired {
			continue
		}
		for i, r := range next {
			if r.Tool == old.Tool && r.Role == old.Role && r.Ready {
				next[i] = old
			}
		}
	}
	n.ExecutionPreflightVersion = req.ExecutionPreflightVersion
	n.ExecutionPreflights = next
}

func explicitPreflightFailure(n domain.Node, tool, role string) bool {
	if !requiresPreflight(n, tool) || n.ExecutionPreflightVersion != domain.ExecutionPreflightVersion {
		return false
	}
	for _, r := range n.ExecutionPreflights {
		if r.Tool == tool && r.Role == role && !r.Ready && r.Code != reprobeRequired {
			return true
		}
	}
	return false
}

func requirePreflightResume(tx *store.Tx, t domain.Task, now time.Time) error {
	if t.HoldReason != "execution_preflight_failed" && t.HoldReason != "human_decision" {
		return nil
	}
	if t.HoldReason == "human_decision" {
		if err := requireFailedRolePreflight(tx, t, now); err != nil {
			return err
		}
	}
	id, err := developmentNode(tx, t)
	if err != nil {
		return err
	}
	if id == "" {
		return nil
	}
	var n domain.Node
	if err = tx.Get("node", id, &n); err != nil {
		return err
	}
	if !executionPreflightReady(n, t.Tool, "implement") || requiresPreflight(n, t.Tool) && (n.LastSeen.IsZero() || now.Sub(n.LastSeen) > 30*time.Second) {
		return domain.Fail("conflict", "原开发节点需要通过最新预检后再确认恢复")
	}
	return nil
}

// The review host and tool can differ from the developer. A successful
// workspace-write check cannot clear a failed read-only launch.
func requireFailedRolePreflight(tx *store.Tx, t domain.Task, now time.Time) error {
	runs, err := store.List[domain.Run](tx, "run")
	if err != nil {
		return err
	}
	for _, run := range runs {
		if run.TaskID != t.ID || run.Generation != t.Generation || !launchEnvironmentFailure(run.FailureKind) ||
			(run.Kind != "review" && run.Kind != "implement") || run.Tool != "codex" {
			continue
		}
		if run.Kind == "implement" && t.DevelopmentNodeID != "" {
			// The existing check covers the original or explicitly reassigned developer.
			continue
		}
		var node domain.Node
		if err := tx.Get("node", run.NodeID, &node); err != nil {
			return err
		}
		if requiresPreflight(node, run.Tool) && (!executionPreflightReady(node, run.Tool, run.Kind) || node.Revoked ||
			node.LastSeen.IsZero() || now.Sub(node.LastSeen) > 30*time.Second) {
			return domain.Fail("conflict", "请先在原执行节点完成对应角色的隔离复检")
		}
	}
	return nil
}
