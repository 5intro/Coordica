package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"encoding/json"
	"fmt"
)

// Node IDs are persisted authority; presentation fields have no such power.
// A directed work share becomes an immutable implementation binding on claim.
func developmentNode(tx *store.Tx, t domain.Task) (string, error) {
	if t.DevelopmentNodeID != "" {
		return t.DevelopmentNodeID, nil
	}
	if t.CodexPilotNodeID != "" {
		return t.CodexPilotNodeID, nil
	}
	if t.WorkShareID == "" {
		return "", nil
	}
	var sh domain.WorkShare
	if err := tx.Get("work_share", t.WorkShareID, &sh); err != nil {
		return "", err
	}
	if !sh.Confirmed {
		return "", nil
	}
	return sh.NodeID, nil
}
func validTaskRouting(tx *store.Tx, p domain.Project, t domain.Task) error {
	for _, id := range []string{t.DevelopmentNodeID, t.ReviewNodeID} {
		if err := validShareNode(tx, id); err != nil {
			return err
		}
	}
	if t.CodexPilotNodeID != "" && (t.DevelopmentNodeID != "" || t.ReviewNodeID != "" || t.MergeNodeID != "") {
		return domain.Fail("invalid_input", "旧内测与普通定向任务不能并用")
	}
	if domain.NodeCenterFinalMerge(p) && t.ReviewNodeID != "" {
		dev, err := developmentNode(tx, t)
		if err != nil {
			return err
		}
		if dev != "" && t.ReviewNodeID == dev {
			return domain.Fail("invalid_input", "独立复核节点不能是原开发节点")
		}
	}
	if t.MergeNodeID == "center" {
		if domain.NodeFinalMerge(p) {
			return domain.Fail("invalid_input", "自主交付模式暂不支持中心代合并；请选择原开发节点")
		}
		return nil
	}
	if t.MergeNodeID != "" {
		if err := validShareNode(tx, t.MergeNodeID); err != nil {
			return err
		}
		dev, err := developmentNode(tx, t)
		if err != nil {
			return err
		}
		// The existing node-local delivery journal cannot be adopted on a
		// different host. Preserve fixed candidate/check/PR authority.
		if !domain.NodeFinalMerge(p) || dev == "" || t.MergeNodeID != dev {
			return domain.Fail("invalid_input", "目前仅支持中心合并或自主交付原开发节点合并；不支持跨节点移交合并")
		}
	}
	return nil
}
func taskDirected(t domain.Task) bool { return t.DevelopmentNodeID != "" || t.WorkShareID != "" }
func reviewEligible(t domain.Task, n domain.Node) bool {
	return t.ReviewNodeID == "" || t.ReviewNodeID == n.ID
}

func (s *Service) BindTaskRouting(ctx context.Context, a Actor, key, id string, in domain.TaskRoutingRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	return s.mutate(ctx, a, key, "task."+id+".routing", in, func(tx *store.Tx) (any, error) {
		var t domain.Task
		if err := tx.Get("task", id, &t); err != nil {
			return nil, err
		}
		if err := version(t.Version, in.ExpectedVersion); err != nil {
			return nil, err
		}
		if deliveryHolding(t) {
			return nil, domain.Fail("conflict", "原交付快照待核对；禁止仅修改主责主机")
		}
		if !reasonValid(in.Reason) {
			return nil, domain.Fail("invalid_input", "必须记录主机确认或换机原因")
		}
		if domain.TaskFinished(t) || t.Verification != nil || t.ScopeContinuation != nil || t.HoldReason == "scope_requested" || t.HoldReason == "scope_denied" || t.CurrentRunID != "" || t.CurrentCandidateID != "" {
			return nil, domain.Fail("conflict", "定向调整要求旧执行停止且无当前候选")
		}
		if err := requireShareStop(tx, t); err != nil {
			return nil, err
		}
		old, err := developmentNode(tx, t)
		if err != nil {
			return nil, err
		}
		if in.DevelopmentNodeID == "" && (old != "" || t.Generation != 0) {
			return nil, domain.Fail("invalid_input", "不得清除已确定的开发主机")
		}
		prevReview, prevMerge, prevPilot := t.ReviewNodeID, t.MergeNodeID, t.CodexPilotNodeID
		t.DevelopmentNodeID, t.ReviewNodeID, t.MergeNodeID = in.DevelopmentNodeID, in.ReviewNodeID, in.MergeNodeID
		// Migration of an old one-shot pilot is an explicit Owner decision; it
		// cannot create or reset retry budget or erase historical Runs.
		if prevPilot != "" {
			if in.DevelopmentNodeID == "" {
				return nil, domain.Fail("invalid_input", "旧内测迁移必须指定普通开发节点")
			}
			t.CodexPilotNodeID = ""
		}
		p, err := getProject(tx)
		if err != nil {
			return nil, err
		}
		// Routing changes create a new authorization version. A pending repair
		// relies on the old, immutable rejected candidate authority even when
		// queueRepair has already cleared CurrentCandidateID.
		if err = requireNoFixedRepairHandoff(tx, t, p); err != nil {
			return nil, err
		}
		if err = validTaskRouting(tx, p, t); err != nil {
			return nil, err
		}
		t.Version++
		t.AuthorizationVersion++
		if err = tx.Put("task", id, t); err != nil {
			return nil, err
		}
		detail := fmt.Sprintf("development=%s -> %s; review=%s -> %s; merge=%s -> %s; legacy_pilot=%s; reason=%s", old, t.DevelopmentNodeID, prevReview, t.ReviewNodeID, prevMerge, t.MergeNodeID, prevPilot, in.Reason)
		return t, s.audit(tx, a, "task.routing_changed", id, detail)
	})
}
