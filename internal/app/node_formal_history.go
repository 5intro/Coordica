package app

import (
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// This is historical node-reported metadata. Never overwrite a task failure
// with a diagnostic, clear a record on an older heartbeat, mutate a Run, or
// use the mere presence of a history record as admission authority.
func mergeNodeFormalHistory(tx *store.Tx, n *domain.Node, in []domain.NodeFormalHistory, now time.Time) error {
	if len(in) > 2 {
		return domain.Fail("invalid_input", "正式诊断历史角色非法")
	}
	roleSeen := map[string]bool{}
	verifyRun := func(id, role string) bool {
		if id == "" {
			return true
		}
		var run domain.Run
		return tx.Get("run", id, &run) == nil && run.ID == id && run.NodeID == n.ID && run.Kind == role && run.Tool == "codex"
	}
	for _, h := range in {
		if (h.Role != "implement" && h.Role != "review") || roleSeen[h.Role] || (h.LastTaskFailure == nil && h.LastDiagnostic == nil) || !domain.ValidNodeFormalObservation(h.LastTaskFailure, "task", now) || !domain.ValidNodeFormalObservation(h.LastDiagnostic, "diagnostic", now) {
			return domain.Fail("invalid_input", "正式诊断历史字段非法")
		}
		roleSeen[h.Role] = true
		if h.LastTaskFailure != nil && !verifyRun(h.LastTaskFailure.RunID, h.Role) || h.LastDiagnostic != nil && !verifyRun(h.LastDiagnostic.RecoveryRunID, h.Role) {
			return domain.Fail("invalid_input", "正式诊断历史与原任务或节点不匹配")
		}
	}
	for _, h := range in {
		i := 0
		for i < len(n.FormalHistory) && n.FormalHistory[i].Role != h.Role {
			i++
		}
		if i == len(n.FormalHistory) {
			n.FormalHistory = append(n.FormalHistory, domain.NodeFormalHistory{Role: h.Role})
		}
		old := &n.FormalHistory[i]
		if h.LastTaskFailure != nil && (old.LastTaskFailure == nil || (h.LastTaskFailure.RunID != old.LastTaskFailure.RunID && h.LastTaskFailure.ObservedAt.After(old.LastTaskFailure.ObservedAt))) {
			old.LastTaskFailure = h.LastTaskFailure
		}
		if h.LastDiagnostic != nil && (old.LastDiagnostic == nil || h.LastDiagnostic.ObservedAt.After(old.LastDiagnostic.ObservedAt)) {
			old.LastDiagnostic = h.LastDiagnostic
		}
	}
	return nil
}
