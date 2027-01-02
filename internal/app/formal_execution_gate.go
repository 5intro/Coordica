package app

import (
	"coordica/internal/domain"
	"coordica/internal/store"
	"errors"
	"reflect"
	"time"
)

func windowsFormalFailureCode(code string) bool {
	switch code {
	case "windows_helper_canceled", "windows_helper_init_failed", "windows_helper_timeout", "windows_command_not_started", "windows_approval_policy_mismatch":
		return true
	}
	return false
}

const formalGateKind = "node_formal_execution_gate"

type formalLaunchGate struct {
	RunID               string
	Role                string
	Code                string
	Recovered           bool
	PendingSeen         bool
	DiagnosticVerified  bool
	ProofObservedAt     time.Time
	ApprovalObservation string
}

func formalGateID(node, role string) string { return node + "_" + role }
func readFormalGate(tx *store.Tx, node, role string) (formalLaunchGate, error) {
	var g formalLaunchGate
	e := tx.Get(formalGateKind, formalGateID(node, role), &g)
	if errors.Is(e, domain.ErrNotFound) {
		e = nil
	}
	return g, e
}
func setFormalRole(n *domain.Node, e domain.NodeFormalEvidence) {
	for i, v := range n.FormalExecution {
		if v.Role == e.Role {
			n.FormalExecution[i] = e
			return
		}
	}
	n.FormalExecution = append(n.FormalExecution, e)
}

// The failure receipt is the authoritative role-specific block. Other role
// telemetry and the original task/candidate/authorization remain unchanged.
func markFormalLaunchGate(tx *store.Tx, n domain.Node, r domain.Run, code string) error {
	prior, e := readFormalGate(tx, n.ID, r.Kind)
	if e != nil {
		return e
	}
	if prior.RunID == r.ID && !prior.Recovered && prior.Code == "windows_approval_policy_mismatch" {
		code = prior.Code
	}
	if e = tx.Put(formalGateKind, formalGateID(n.ID, r.Kind), formalLaunchGate{RunID: r.ID, Role: r.Kind, Code: code}); e != nil {
		return e
	}
	setFormalRole(&n, domain.NodeFormalEvidence{Role: r.Kind, State: "blocked", Code: code})
	for i, v := range n.ExecutionPreflights {
		if v.Tool == r.Tool && v.Role == r.Kind && v.Ready {
			n.ExecutionPreflights[i].Ready = false
			n.ExecutionPreflights[i].Code = reprobeRequired
		}
	}
	return tx.Put("node", n.ID, n)
}

// Old supplemental reports are advisory. Omission, a stale positive report,
// or a basic sandbox probe cannot clear a known actual failure. New explicit
// recovery evidence is handled separately, after matching the exact Run.
func mergeFormalRuntimeEvidence(tx *store.Tx, n *domain.Node, reported []domain.NodeFormalEvidence) error {
	for _, role := range []string{"implement", "review"} {
		gate, e := readFormalGate(tx, n.ID, role)
		if e != nil {
			return e
		}
		if gate.RunID != "" && !gate.Recovered {
			setFormalRole(n, domain.NodeFormalEvidence{Role: role, State: "blocked", Code: gate.Code})
			continue
		}
		for _, v := range reported {
			if v.Role != role {
				continue
			}
			if gate.RunID != "" && gate.Recovered && v.State == "blocked" {
				continue
			} // eventual older report cannot undo matched recovery
			setFormalRole(n, v)
		}
	}
	return nil
}

func latestFormalFailedRun(t domain.Task, runs []domain.Run) *domain.Run {
	if t.Generation == 0 {
		return nil
	}
	for _, r := range runs {
		if r.TaskID == t.ID && r.Generation == t.Generation && r.Tool == "codex" && windowsFormalFailureCode(r.FailureKind) && (r.Kind == "implement" || r.Kind == "review") {
			copy := r
			return &copy
		}
	}
	return nil
}

func requireFormalFailedRunResume(tx *store.Tx, t domain.Task, r domain.Run, now time.Time) error {
	if r.TaskID != t.ID || r.Generation != t.Generation || !r.Quiescent || active(r) || r.State == "lost" || r.FinishedAt == nil || r.AuthorizationVersion != t.AuthorizationVersion {
		return domain.Fail("conflict", "原正式执行停止或授权尚未确认")
	}
	p, e := getProject(tx)
	if e != nil {
		return e
	}
	if !receiptMatchesTask(r, t, p) {
		return domain.Fail("conflict", "原正式执行授权或固定输入已变化")
	}
	var n domain.Node
	if e = tx.Get("node", r.NodeID, &n); e != nil {
		return e
	}
	if !requiresPreflight(n, r.Tool) || n.Revoked || n.Draining || n.DisabledNewWork || n.LastSeen.IsZero() || now.Sub(n.LastSeen) < 0 || now.Sub(n.LastSeen) > 30*time.Second || !executionPreflightReady(n, r.Tool, r.Kind) {
		return domain.Fail("conflict", "原节点对应角色需要新的正式诊断及隔离复检；不能由其他角色的预检代替")
	}
	if r.Kind == "review" {
		if t.ReviewNodeID != "" && t.ReviewNodeID != r.NodeID || t.CurrentCandidateID != r.CandidateID {
			return domain.Fail("conflict", "原审查节点或固定候选已变化")
		}
		var c domain.Candidate
		if e = tx.Get("candidate", r.CandidateID, &c); e != nil {
			return e
		}
		if c.TaskID != t.ID || c.Commit != r.Base || c.AuthorizationVersion != t.AuthorizationVersion || c.PolicyVersion != p.PolicyVersion || c.State != "reviewing" || c.Review != nil {
			return domain.Fail("conflict", "原审查固定候选或审查状态已变化")
		}
	} else {
		if !deliveryHolding(t) && !formalCleanInput(r) {
			return domain.Fail("conflict", "原开发工作区没有可核对的固定成果或未执行证明；保留原材料，不能从主干重做")
		}
		node, e := developmentNode(tx, t)
		if e != nil {
			return e
		}
		if node != "" && node != r.NodeID {
			return domain.Fail("conflict", "原开发节点归属已变化")
		}
	}
	return nil
}

func formalRetryMatches(t domain.Task, p domain.Project, r domain.Run, n domain.Node, tool, kind, base string, c *domain.Candidate, deliveryResume bool) bool {
	if !r.Quiescent || active(r) || r.State == "lost" || r.FinishedAt == nil || !receiptMatchesTask(r, t, p) || r.NodeID != n.ID || r.Kind != kind || r.Tool != tool {
		return false
	}
	if kind == "review" {
		return c != nil && c.ID == r.CandidateID && c.Commit == r.Base && base == r.Base
	}
	if deliveryResume {
		return t.DeliveryOutcome != nil && t.DeliveryOutcome.SourceRunID == r.ID && t.DeliveryOutcome.OriginalNodeID == r.NodeID
	}
	// Existing fixed repair/continuation gates still select and validate the
	// work input. Never silently fall back to a changed main on formal retry.
	return formalCleanInput(r) && base == r.Base
}

func formalCleanInput(r domain.Run) bool {
	return r.DeliveryOutcome != nil && r.DeliveryOutcome.ProcessState == "not_started" || r.ScopePreservation != nil && r.ScopePreservation.State == "clean" && r.ScopePreservation.Base == r.Base
}

// Explicit formal diagnostic success cannot be inferred from passive ready
// telemetry. Only the accepted diagnostic for this exact stopped Run, followed
// by fresh independent presence with actual role-specific isolation evidence,
// can remove the role block. The task's original recovery remains separate.
func observeFormalGateDiagnostic(tx *store.Tx, n *domain.Node, in []domain.NodeFormalHistory, now time.Time) error {
	if !windowsAdmissionNode(*n) {
		return nil
	}
	for _, h := range in {
		d := h.LastDiagnostic
		if d == nil {
			continue
		}
		gate, e := readFormalGate(tx, n.ID, h.Role)
		if e != nil {
			return e
		}
		if gate.RunID == "" || gate.Recovered || gate.Role != h.Role {
			continue
		}
		// Only the exact accepted latest object can change a pending gate;
		// contradictory records with the same timestamp fail closed.
		current := false
		for _, v := range n.FormalHistory {
			if v.Role == h.Role && reflect.DeepEqual(v.LastDiagnostic, d) {
				current = true
			}
		}
		if !current {
			continue
		}
		valid := d.RecoveryRunID == gate.RunID && d.Code == "ready" && d.Ready && d.CommandVerified && d.TreeStopped && d.ApprovalObservation != "mismatch" && d.ProcessExit != nil && *d.ProcessExit == 0 && d.Stage == "formal_verification" && d.EvidenceSource == "formal_probe" && (gate.Code != "windows_approval_policy_mismatch" || d.ApprovalObservation == "matches")
		if !valid {
			// A newer accepted negative/unbound diagnostic invalidates a proof
			// waiting for the independent basic sample. It cannot prove recovery.
			if gate.DiagnosticVerified && d.ObservedAt.After(gate.ProofObservedAt) {
				gate.DiagnosticVerified = false
				gate.ProofObservedAt = time.Time{}
				gate.ApprovalObservation = ""
				if e = tx.Put(formalGateKind, formalGateID(n.ID, h.Role), gate); e != nil {
					return e
				}
			}
			continue
		}
		var run domain.Run
		if e = tx.Get("run", gate.RunID, &run); e != nil {
			return e
		}
		if run.NodeID != n.ID || run.Kind != h.Role || run.Tool != "codex" || !run.Quiescent || active(run) || run.State == "lost" || run.FinishedAt == nil || !windowsFormalFailureCode(run.FailureKind) {
			continue
		}
		gate.DiagnosticVerified = true
		gate.ProofObservedAt = d.ObservedAt
		gate.ApprovalObservation = d.ApprovalObservation
		if gate.PendingSeen && !n.LastSeen.IsZero() && now.Sub(n.LastSeen) >= 0 && now.Sub(n.LastSeen) <= 30*time.Second && currentRoleIsolation(*n, h.Role) {
			gate.Recovered = true
			setFormalRole(n, domain.NodeFormalEvidence{Role: h.Role, State: "verified", Code: "ready", ApprovalObservation: d.ApprovalObservation})
		}
		if e = tx.Put(formalGateKind, formalGateID(n.ID, h.Role), gate); e != nil {
			return e
		}
	}
	return nil
}

func currentRoleIsolation(n domain.Node, role string) bool {
	if n.ExecutionPreflightVersion != domain.ExecutionPreflightVersion {
		return false
	}
	for _, v := range n.ExecutionPreflights {
		if v.Tool == "codex" && v.Role == role && v.Ready && v.Code == "ready" && v.IsolationRead && ((role == "implement" && v.IsolationWrite && !v.IsolationReadOnly) || (role == "review" && v.IsolationReadOnly && !v.IsolationWrite)) {
			return true
		}
	}
	return false
}

func observeFormalGatePresence(tx *store.Tx, n *domain.Node, req domain.ClaimRequest) error {
	if !windowsAdmissionNode(*n) {
		return nil
	}
	for _, role := range []string{"implement", "review"} {
		gate, e := readFormalGate(tx, n.ID, role)
		if e != nil {
			return e
		}
		if gate.RunID == "" || gate.Recovered {
			continue
		}
		previous := gate
		ready := false
		for _, r := range req.ExecutionPreflights {
			if r.Tool == "codex" && r.Role == role && r.Ready {
				ready = true
			}
		}
		if req.ExecutionPreflightVersion == domain.ExecutionPreflightVersion && !ready {
			gate.PendingSeen = true
		}
		if gate.PendingSeen && gate.DiagnosticVerified && currentRoleIsolation(*n, role) {
			gate.Recovered = true
			setFormalRole(n, domain.NodeFormalEvidence{Role: role, State: "verified", Code: "ready", ApprovalObservation: gate.ApprovalObservation})
		}
		if gate != previous {
			if e = tx.Put(formalGateKind, formalGateID(n.ID, role), gate); e != nil {
				return e
			}
		}
	}
	return nil
}
