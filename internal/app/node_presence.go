package app

import (
	"context"
	"regexp"
	"time"

	"coordica/internal/domain"
	"coordica/internal/selfupdate"
	"coordica/internal/store"
)

// ReportNodePresence records telemetry independently of execution admission.
// It cannot claim work, extend a Run lease or provide proof of process exit.
// Like Run heartbeats it uses receipt time, without a replayable work result.
func (s *Service) ReportNodePresence(ctx context.Context, a Actor, in domain.ClaimRequest) error {
	if err := domain.ValidateCapabilities(in.Capabilities); err != nil {
		return err
	}
	if err := validatePreflights(in); err != nil {
		return err
	}
	return s.DB.Update(ctx, func(tx *store.Tx) error {
		if _, err := nodeConsoleActor(tx, a); err != nil {
			return err
		}
		// nodeConsoleActor returns a redacted view; retain the stored identity
		// and all Owner scheduling settings when updating telemetry.
		var node domain.Node
		if err := tx.Get("node", a.NodeID, &node); err != nil {
			return err
		}
		node.LastSeen = s.Now()
		node.Capabilities = in.Capabilities
		copyPreflightReceipt(&node, in)
		if err := observeFormalGatePresence(tx, &node, in); err != nil {
			return err
		}

		node.NodeDeliveryRepository = validDeliveryRepository(in.NodeDeliveryRepository)
		node.NodeCenterMergeVersion = validNodeCenterMergeVersion(in.NodeCenterMergeVersion)
		node.FixedHandoffVersion = in.FixedHandoffVersion
		if err := rememberClaimPresence(tx, node, in, node.LastSeen); err != nil {
			return err
		}
		return tx.Put("node", node.ID, node)
	})
}

func (s *Service) ReportNodeRuntime(ctx context.Context, a Actor, in domain.NodeRuntimeReport) error {
	identity, ok := selfupdate.ValidateRuntimeReport(in, s.Now())
	if !validCodexDiagnostics(in.CodexDiagnostics, s.Now()) {
		return domain.Fail("invalid_input", "Codex 诊断历史报告非法")
	}
	seen := map[string]bool{}
	if len(in.Formal) > 2 {
		return domain.Fail("invalid_input", "正式执行诊断报告非法")
	}
	for _, e := range in.Formal {
		if (e.Role != "implement" && e.Role != "review") || seen[e.Role] {
			return domain.Fail("invalid_input", "正式执行诊断角色非法")
		}
		seen[e.Role] = true
		switch e.State {
		case "blocked":
			if !windowsFormalFailureCode(e.Code) {
				return domain.Fail("invalid_input", "正式执行诊断分类非法")
			}
		case "verified":
			if e.Code != "ready" {
				return domain.Fail("invalid_input", "正式执行诊断分类非法")
			}
		default:
			return domain.Fail("invalid_input", "正式执行诊断状态非法")
		}
		switch e.ApprovalObservation {
		case "", "not_reported", "matches", "mismatch":
		default:
			return domain.Fail("invalid_input", "审批策略报告非法")
		}
	}
	if !ok {
		return domain.Fail("invalid_input", "节点运行版本报告不合法")
	}
	return s.DB.Update(ctx, func(tx *store.Tx) error {
		if _, err := nodeConsoleActor(tx, a); err != nil {
			return err
		}
		var n domain.Node
		if err := tx.Get("node", a.NodeID, &n); err != nil {
			return err
		}
		n.RuntimeIdentity = &identity
		if err := mergeNodeFormalHistory(tx, &n, in.FormalHistory, s.Now()); err != nil {
			return err
		}
		if in.CodexDiagnostics != nil {
			n.CodexDiagnostics = in.CodexDiagnostics
		}
		if err := mergeFormalRuntimeEvidence(tx, &n, in.Formal); err != nil {
			return err
		}
		if err := observeFormalGateDiagnostic(tx, &n, in.FormalHistory, s.Now()); err != nil {
			return err
		}
		return tx.Put("node", n.ID, n)
	})
}

var diagnosticCLIVersion = regexp.MustCompile(`^[vV]?[0-9]{1,8}\.[0-9]{1,8}(\.[0-9]{1,8})?([-+][a-zA-Z0-9.-]{1,40})?$`)
var diagnosticDesktopVersion = regexp.MustCompile(`^[0-9]{1,5}(\.[0-9]{1,5}){3}$`)

func validCodexDiagnostics(d *domain.NodeCodexDiagnostics, now time.Time) bool {
	if d == nil {
		return true
	}
	if domain.SafeCodexSource(d.Source) != d.Source || domain.SafeCodexDiscoveryCode(d.DiscoveryCode) != d.DiscoveryCode ||
		d.CLI != "" && !diagnosticCLIVersion.MatchString(d.CLI) || d.DesktopVersion != "" && !diagnosticDesktopVersion.MatchString(d.DesktopVersion) || len(d.Roles) > 2 {
		return false
	}
	validTime := func(t *time.Time) bool {
		return t == nil || !t.IsZero() && t.Year() >= 2000 && !t.After(now.Add(time.Hour))
	}
	if !validTime(d.LastDiscoveryAt) {
		return false
	}
	seen := map[string]bool{}
	for _, r := range d.Roles {
		if (r.Role != "implement" && r.Role != "review") || seen[r.Role] || !validTime(r.LastCommandSuccessAt) || !validTime(r.LastDiagnosticSuccessAt) {
			return false
		}
		seen[r.Role] = true
	}
	return true
}
