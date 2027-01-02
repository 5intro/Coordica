package app

import (
	"coordica/internal/domain"
	"coordica/internal/store"
	"errors"
	"strings"
	"time"
)

func validPreflightCode(code string) bool {
	switch code {
	case "ready", "windows_sandbox_config", "windows_sandbox_proxy_config", "windows_sandbox_probe_failed", "windows_sandbox_read_failed", "windows_sandbox_write_failed", "windows_sandbox_readonly_violation", "windows_command_denied", "windows_startup_encoding", "windows_network", "windows_execution_unready":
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
		if r.ProxyInheritance != "" && r.ProxyInheritance != "matches_presence" && r.ProxyInheritance != "mismatch" {
			return domain.Fail("invalid_input", "预检代理证据无效")
		}
		if r.NetworkState != "" && r.NetworkState != "not_tested" && r.NetworkState != "reported_unavailable" {
			return domain.Fail("invalid_input", "预检网络证据无效")
		}
		if (r.IsolationWrite || r.IsolationReadOnly) && !r.IsolationRead || r.IsolationWrite && r.IsolationReadOnly {
			return domain.Fail("invalid_input", "预检隔离证据无效")
		}
		seen[key] = true
	}
	return nil
}

func windowsAdmissionNode(n domain.Node) bool {
	platform := strings.ToLower(n.Platform)
	return platform == "windows" || strings.HasPrefix(platform, "windows/") || strings.HasPrefix(platform, "windows-")
}

func requiresPreflight(n domain.Node, tool string) bool {
	return windowsAdmissionNode(n) && tool == "codex"
}

// Record the independent presence payload and receiver time, not a replayable
// Claim request or claim receipt. The same payload digest covers the reported
// tool capabilities, role-specific proof, and negotiated protocol versions.
// Local proof details and paths remain absent from this record.
type claimPresence struct {
	Digest     string
	ObservedAt time.Time
}

func rememberClaimPresence(tx *store.Tx, n domain.Node, req domain.ClaimRequest, now time.Time) error {
	if !windowsAdmissionNode(n) {
		return nil
	}
	digest, err := mutationDigest("presence", "run.claim.presence", req)
	if err != nil {
		return err
	}
	return tx.Put("node_claim_presence", n.ID, claimPresence{Digest: digest, ObservedAt: now})
}

// New Windows claims must agree with the latest independent presence. The
// transaction is entered only after the ordinary idempotency replay check:
// a real existing Run or earlier null assignment still replays unchanged.
// Legacy Windows nodes without independent presence may use their prior
// non-Codex path, but cannot obtain native Codex authority.
func freshWindowsClaimPresence(tx *store.Tx, n domain.Node, req domain.ClaimRequest, now time.Time) (bound, allowed bool, err error) {
	var observed claimPresence
	if err = tx.Get("node_claim_presence", n.ID, &observed); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return false, req.ExecutionPreflightVersion == 0, nil
		}
		return false, false, err
	}
	digest, err := mutationDigest("presence", "run.claim.presence", req)
	if err != nil {
		return true, false, err
	}
	age := now.Sub(observed.ObservedAt)
	return true, !observed.ObservedAt.IsZero() && age >= 0 && age <= 30*time.Second && digest == observed.Digest, nil
}
func executionPreflightReady(n domain.Node, tool, role string) bool {
	if !requiresPreflight(n, tool) {
		return true
	}
	if n.ExecutionPreflightVersion != domain.ExecutionPreflightVersion {
		return false
	}
	for _, f := range n.FormalExecution {
		if f.Role == role && f.State == "blocked" {
			return false
		}
	}
	for _, r := range n.ExecutionPreflights {
		if r.Tool == tool && r.Role == role && r.Ready && r.Code == "ready" {
			return true
		}
	}
	return false
}
func validExecutionFailureCode(code string) bool {
	if code == "" || windowsFormalFailureCode(code) {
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
	if windowsFormalFailureCode(code) {
		return markFormalLaunchGate(tx, n, run, code)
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
	runs, err := store.List[domain.Run](tx, "run")
	if err != nil {
		return err
	}
	if prior := latestFormalFailedRun(t, runs); prior != nil {
		return requireFormalFailedRunResume(tx, t, *prior, now)
	}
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
	if !executionPreflightReady(n, t.Tool, "implement") || requiresPreflight(n, t.Tool) && (n.LastSeen.IsZero() || now.Sub(n.LastSeen) < 0 || now.Sub(n.LastSeen) > 30*time.Second) {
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
			node.LastSeen.IsZero() || now.Sub(node.LastSeen) < 0 || now.Sub(node.LastSeen) > 30*time.Second) {
			return domain.Fail("conflict", "请先在原执行节点完成对应角色的隔离复检")
		}
	}
	return nil
}

// No retry allowance is spent to release a pre-execution system hold.
// This cannot restore a repair input or reactivate an Owner decision. In
// particular, the role check cannot be replaced by a review-only receipt.
func automaticPreclaimRecovery(settings domain.AutomationSettings, task domain.Task, node domain.Node, runs []domain.Run) bool {
	if !settings.Enabled || task.HoldReason != "execution_preflight_failed" || task.State != "ready" ||
		task.ApprovedVersion == 0 || task.DevelopmentNodeID != node.ID || task.Tool != "codex" ||
		task.LeaderApproval != nil || task.Generation != 0 || task.CurrentRunID != "" || task.ReservedSeconds != 0 ||
		task.CurrentCandidateID != "" || task.ScopeContinuation != nil || task.DeliveryOutcome != nil ||
		task.Repairs != 0 || task.Retries != 0 || !requiresPreflight(node, task.Tool) ||
		node.Revoked || node.Draining || node.DisabledNewWork || !executionPreflightReady(node, task.Tool, "implement") {
		return false
	}
	for _, run := range runs {
		if run.TaskID == task.ID {
			return false
		}
	}
	return true
}
