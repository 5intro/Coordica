package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

func validShareNode(tx *store.Tx, id string) error {
	if id == "" {
		return nil
	}
	var n domain.Node
	if err := tx.Get("node", id, &n); err != nil || n.Revoked {
		return domain.Fail("invalid_input", "主责节点未配对或已撤销")
	}
	return nil
}

func (s *Service) CreateWorkShare(ctx context.Context, a Actor, key string, in domain.WorkShareCreateRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	return s.mutate(ctx, a, key, "work_share.create", in, func(tx *store.Tx) (any, error) {
		if _, err := getProject(tx); err != nil {
			return nil, err
		}
		title := strings.TrimSpace(in.Title)
		if title == "" || len([]rune(title)) > 160 {
			return nil, domain.Fail("invalid_input", "需要有效工作份额名称")
		}
		if err := validShareNode(tx, in.NodeID); err != nil {
			return nil, err
		}
		sh := domain.WorkShare{ID: ID("share_"), Version: 1, Title: title, NodeID: in.NodeID, Confirmed: true, CreatedAt: s.Now(), UpdatedAt: s.Now()}
		if err := tx.Put("work_share", sh.ID, sh); err != nil {
			return nil, err
		}
		return sh, s.audit(tx, a, "work_share.created", sh.ID, sh.NodeID)
	})
}

func shareTaskMutable(tx *store.Tx, t domain.Task) error {
	if deliveryHolding(t) {
		return domain.Fail("conflict", "原交付快照待核对；禁止仅修改工作份额或主责主机")
	}
	if domain.TaskFinished(t) || t.CurrentRunID != "" || t.CurrentCandidateID != "" || t.CodexPilotNodeID != "" || t.ScopeContinuation != nil || t.HoldReason == "scope_requested" || t.HoldReason == "scope_denied" {
		return domain.Fail("conflict", "任务必须无当前执行或候选，且未结束")
	}
	if err := requireShareStop(tx, t); err != nil {
		return err
	}
	project, err := getProject(tx)
	if err != nil {
		return err
	}
	return requireNoFixedRepairHandoff(tx, t, project)
}

func requireShareStop(tx *store.Tx, t domain.Task) error {
	var delivery nodeDeliveryBinding
	if err := tx.Get("node_delivery", t.ID, &delivery); err == nil {
		if delivery.Phase != "merged" {
			return domain.Fail("conflict", "原节点交付尚未确认停止或核对，不可转派")
		}
	} else if !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	return requireQuiescence(tx, t.ID)
}
func reasonValid(s string) bool { return strings.TrimSpace(s) != "" && len([]rune(s)) <= 1000 }

func (s *Service) BindWorkShare(ctx context.Context, a Actor, key, id string, in domain.WorkShareBindRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	return s.mutate(ctx, a, key, "work_share."+id+".bind", in, func(tx *store.Tx) (any, error) {
		var sh domain.WorkShare
		if err := tx.Get("work_share", id, &sh); err != nil {
			return nil, err
		}
		if err := version(sh.Version, in.ExpectedVersion); err != nil {
			return nil, err
		}
		if !reasonValid(in.Reason) {
			return nil, domain.Fail("invalid_input", "必须记录交接原因")
		}
		if err := validShareNode(tx, in.NodeID); err != nil {
			return nil, err
		}
		tasks, err := store.List[domain.Task](tx, "task")
		if err != nil {
			return nil, err
		}
		if sh.NodeID != in.NodeID || !sh.Confirmed {
			for _, t := range tasks {
				if t.WorkShareID != id {
					continue
				}
				// Cancellation marks the task finished before the Run stops.
				// Keep its history immutable but still fence the share handoff.
				if t.State == "cancelled" {
					if err = requireShareStop(tx, t); err != nil {
						return nil, err
					}
					continue
				}
				if domain.TaskFinished(t) {
					continue
				}
				if err = shareTaskMutable(tx, t); err != nil {
					return nil, err
				}
				if t.DevelopmentNodeID != "" && t.DevelopmentNodeID == sh.NodeID {
					if in.NodeID == "" {
						return nil, domain.Fail("conflict", "不得解除已固定任务主机；请先显式指定目标")
					}
					if t.MergeNodeID == t.DevelopmentNodeID {
						t.MergeNodeID = in.NodeID
					}
					t.DevelopmentNodeID = in.NodeID
					if err = s.audit(tx, a, "task.routing_changed", t.ID, fmt.Sprintf("development=%s -> %s; share handoff: %s", sh.NodeID, in.NodeID, in.Reason)); err != nil {
						return nil, err
					}
				}
				t.Version++
				t.AuthorizationVersion++
				if err = tx.Put("task", t.ID, t); err != nil {
					return nil, err
				}
			}
			sh.Handoffs = append(sh.Handoffs, domain.WorkShareHandoff{FromNodeID: sh.NodeID, ToNodeID: in.NodeID, Reason: strings.TrimSpace(in.Reason), State: "confirmed_stopped", CreatedAt: s.Now()})
		}
		old := sh.NodeID
		sh.NodeID = in.NodeID
		// The pending suggestion must not preselect the next handoff.
		// The original Leader choice remains in work_share.proposed.
		sh.ProposedNodeID = ""
		sh.Confirmed = true
		sh.Version++
		sh.UpdatedAt = s.Now()
		if err = tx.Put("work_share", id, sh); err != nil {
			return nil, err
		}
		return sh, s.audit(tx, a, "work_share.bound", id, fmt.Sprintf("%s -> %s: %s", old, sh.NodeID, in.Reason))
	})
}

func (s *Service) BindTaskWorkShare(ctx context.Context, a Actor, key, id string, in domain.TaskWorkShareRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	return s.mutate(ctx, a, key, "task."+id+".work_share", in, func(tx *store.Tx) (any, error) {
		var t domain.Task
		if err := tx.Get("task", id, &t); err != nil {
			return nil, err
		}
		if err := version(t.Version, in.ExpectedVersion); err != nil {
			return nil, err
		}
		if !reasonValid(in.Reason) {
			return nil, domain.Fail("invalid_input", "必须记录转派原因")
		}
		if err := shareTaskMutable(tx, t); err != nil {
			return nil, err
		}
		if in.WorkShareID != "" {
			var sh domain.WorkShare
			if err := tx.Get("work_share", in.WorkShareID, &sh); err != nil {
				return nil, err
			}
		}
		// Explicit reassignment is a task-local override; future children inherit it.
		old := t.WorkShareID
		t.WorkShareID = in.WorkShareID
		// A task already pinned to a host remains pinned. Reassign that
		// persistent host with the explicit task routing operation.

		t.Version++
		t.AuthorizationVersion++
		if err := tx.Put("task", id, t); err != nil {
			return nil, err
		}
		return t, s.audit(tx, a, "task.work_share_changed", t.ID, fmt.Sprintf("%s -> %s: %s", old, t.WorkShareID, in.Reason))
	})
}

func inheritWorkShare(tx *store.Tx, t *domain.Task) error {
	if t.ParentTaskID != "" {
		var parent domain.Task
		if err := tx.Get("task", t.ParentTaskID, &parent); err != nil {
			return domain.Fail("invalid_input", "父任务不存在")
		}
		if t.WorkShareID == "" {
			t.WorkShareID = parent.WorkShareID
		}
		// The task form echoes the parent's share. This does not override
		// an explicit development host selected for that parent.
		if t.WorkShareID == parent.WorkShareID && t.DevelopmentNodeID == "" {
			t.DevelopmentNodeID = parent.DevelopmentNodeID
		}
	}
	if t.WorkShareID != "" {
		if t.CodexPilotNodeID != "" {
			return domain.Fail("invalid_input", "定向份额不可与旧内测固定节点并用")
		}
		var sh domain.WorkShare
		if err := tx.Get("work_share", t.WorkShareID, &sh); err != nil {
			return domain.Fail("invalid_input", "工作份额不存在")
		}
	}
	return nil
}

// Apply to implementation and repair, but retain independent review routing.
func shareClaimEligible(tx *store.Tx, t domain.Task, n domain.Node) (bool, error) {
	if t.State == "awaiting_integration" {
		if !reviewEligible(t, n) {
			return false, nil
		}
		p, err := getProject(tx)
		if err != nil {
			return false, err
		}
		if t.CurrentCandidateID != "" {
			var current domain.Candidate
			if err = tx.Get("candidate", t.CurrentCandidateID, &current); err != nil {
				return false, err
			}
			p, err = effectiveCandidatePublication(tx, p, current)
			if err != nil {
				return false, err
			}
		}
		if !domain.NodeCenterFinalMerge(p) {
			return true, nil
		}
		// Claim eligibility for independent review is not the member's
		// self-review. Use the actual source Run, not display-name/role guesses.
		if t.CurrentCandidateID == "" {
			return false, nil
		}
		var c domain.Candidate
		if err = tx.Get("candidate", t.CurrentCandidateID, &c); err != nil {
			return false, err
		}
		var source domain.Run
		if err = tx.Get("run", c.SourceRunID, &source); err != nil {
			return false, err
		}
		return source.Kind == "implement" && source.TaskID == t.ID && source.NodeID != "" && source.NodeID != n.ID, nil
	}
	if t.State != "ready" || t.CodexPilotNodeID != "" || t.Verification != nil {
		return true, nil
	}
	if t.MergeNodeID != "" && t.MergeNodeID != "center" && t.MergeNodeID != n.ID {
		return false, nil
	}
	if t.DevelopmentNodeID != "" {
		return n.ID == t.DevelopmentNodeID && !n.Revoked, nil
	}
	if t.WorkShareID == "" {
		shares, err := store.List[domain.WorkShare](tx, "work_share")
		return len(shares) == 0, err
	}
	var sh domain.WorkShare
	if err := tx.Get("work_share", t.WorkShareID, &sh); err != nil {
		return false, err
	}
	return sh.Confirmed && sh.NodeID != "" && sh.NodeID == n.ID && !n.Revoked, nil
}

func sharePresentation(tx *store.Tx, t *domain.Task, shares []domain.WorkShare, now time.Time) error {
	p, err := getProject(tx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	if t.CodexPilotNodeID != "" || t.Verification != nil {
		return nil
	}
	if len(shares) == 0 && !domain.NodePublication(p) && !taskDirected(*t) && t.ReviewNodeID == "" {
		return nil
	}
	nodeID, err := developmentNode(tx, *t)
	if err != nil {
		return err
	}
	t.AssignedNodeID = nodeID
	if domain.TaskFinished(*t) || t.CurrentRunID != "" {
		return nil
	}
	review := t.State == "awaiting_integration"
	if review {
		if t.ReviewNodeID == "" {
			return nil
		}
		var c domain.Candidate
		if err = tx.Get("candidate", t.CurrentCandidateID, &c); err != nil || c.State != "reviewing" || c.Review != nil {
			return nil
		}
		nodeID = t.ReviewNodeID
	} else if nodeID == "" {
		if t.WorkShareID == "" {
			t.DispatchWaitReason = "unassigned_share"
			return nil
		}
		var sh domain.WorkShare
		if err = tx.Get("work_share", t.WorkShareID, &sh); err != nil {
			return err
		}
		if !sh.Confirmed {
			t.DispatchWaitReason = "unconfirmed_share"
		} else {
			t.DispatchWaitReason = "unbound_node"
		}
		return nil
	}
	var n domain.Node
	if err = tx.Get("node", nodeID, &n); err != nil {
		return err
	}
	if n.Revoked {
		t.DispatchWaitReason = "revoked_node"
		return nil
	}
	if n.DisabledNewWork || n.Draining {
		t.DispatchWaitReason = "node_disabled"
		return nil
	}
	if n.LastSeen.IsZero() || now.Sub(n.LastSeen) > 30*time.Second {
		t.DispatchWaitReason = "offline_node"
		return nil
	}
	if !review && !nodeDeliveryEligible(p, n) {
		t.DispatchWaitReason = "node_delivery_unavailable"
		return nil
	}
	settings, err := automation(tx)
	if err != nil {
		return err
	}
	if review {
		compatible := false
		for _, cap := range n.Capabilities {
			_, _, valid := taskExecution(n, cap.Tool, settings)
			compatible = compatible || valid && cap.Review && available(n.Capabilities, cap.Tool) && nodeAllows(n, cap.Tool, "review") && executionPreflightReady(n, cap.Tool, "review")
		}
		if !compatible {
			t.DispatchWaitReason = "incompatible_node"
		}
		return nil
	}
	_, _, compatible := taskExecution(n, t.Tool, settings)
	if !executionPreflightReady(n, t.Tool, "implement") {
		t.DispatchWaitReason = "execution_preflight_required"
		return nil
	}
	if !compatible || !available(n.Capabilities, t.Tool) || !nodeAllows(n, t.Tool, "implement") {
		t.DispatchWaitReason = "incompatible_node"
		return nil
	}
	for _, id := range t.Dependencies {
		var dep domain.Task
		if err = tx.Get("task", id, &dep); err != nil {
			return err
		}
		if dep.State != "integrated" && dep.State != "verified" {
			t.DispatchWaitReason = "dependency_pending"
			return nil
		}
	}
	return nil
}

func assignedShareTask(tx *store.Tx, t domain.Task, nodeID string) (bool, error) {
	if t.DevelopmentNodeID != "" {
		return t.DevelopmentNodeID == nodeID, nil
	}
	if t.WorkShareID == "" {
		return false, nil
	}
	var sh domain.WorkShare
	if err := tx.Get("work_share", t.WorkShareID, &sh); err != nil {
		return false, err
	}
	return sh.Confirmed && sh.NodeID != "" && sh.NodeID == nodeID, nil
}

// Leader proposals create unconfirmed shares atomically with the derived work.
// Exact titles select an existing proposed share only when unambiguous; any
// subsequent reassignment is an explicit Owner operation, never model output.
func (s *Service) proposeWorkShare(tx *store.Tx, t *domain.Task, q domain.TaskProposal) error {
	title := strings.TrimSpace(q.WorkShareTitle)
	if title == "" {
		if q.ProposedNodeID != "" {
			return domain.Fail("invalid_input", "建议节点必须对应新工作份额")
		}
		return inheritWorkShare(tx, t)
	}
	if t.WorkShareID != "" || len([]rune(title)) > 160 {
		return domain.Fail("invalid_input", "工作份额建议不明确")
	}
	if err := validShareNode(tx, q.ProposedNodeID); err != nil {
		return err
	}
	shares, err := store.List[domain.WorkShare](tx, "work_share")
	if err != nil {
		return err
	}
	for _, sh := range shares {
		if sh.Title != title {
			continue
		}
		if sh.Confirmed || t.WorkShareID != "" || q.ProposedNodeID != sh.ProposedNodeID {
			return domain.Fail("conflict", "同名工作份额或建议节点不同，请使用明确 ID")
		}
		t.WorkShareID = sh.ID
	}
	if t.WorkShareID == "" {
		sh := domain.WorkShare{ID: ID("share_"), Version: 1, Title: title, ProposedNodeID: q.ProposedNodeID, CreatedAt: s.Now(), UpdatedAt: s.Now()}
		if err = tx.Put("work_share", sh.ID, sh); err != nil {
			return err
		}
		if err = s.audit(tx, Actor{ID: "leader"}, "work_share.proposed", sh.ID, sh.ProposedNodeID); err != nil {
			return err
		}
		t.WorkShareID = sh.ID
	}
	return inheritWorkShare(tx, t)
}
