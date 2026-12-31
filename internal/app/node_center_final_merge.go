package app

import (
	"context"
	"errors"
	"reflect"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// Validate the fixed handoff AND distinct stopped review Run before Center can
// reserve the hosted merge intent. Local self-review is only member evidence;
// it is never remote approval or independent review.
func centerFinalMergeEvidence(tx *store.Tx, t domain.Task, c domain.Candidate, b nodeDeliveryBinding) error {
	g, last := b.Grant, b.LastReceipt
	if !g.CenterFinalMerge || b.Phase != "review_wait" || b.MergeIntentID != "" || last == nil || last.Stage != "review_wait" ||
		!reflect.DeepEqual(last.Grant, g) || last.Evidence == nil || last.PullRequest == nil || last.PullRequest.State != "open" ||
		!last.Evidence.Quiescent || last.Evidence.SelfReview != "reviewed" || last.Evidence.Head != c.Commit ||
		!domain.ChecksPassed(g.Checks, last.Evidence.Checks) ||
		c.PullRequest == nil || c.PullRequest.Number != last.PullRequest.Number || c.PullRequest.Branch != g.Spec.Branch ||
		last.PullRequest.Head != c.Commit || last.PullRequest.Base != c.Main || c.Review == nil || c.Review.RunID == "" {
		return domain.Fail("conflict", "缺少固定节点自测、原 PR 或独立复核证据")
	}
	return independentCenterReview(tx, t, c, g.NodeID)
}

func independentCenterReview(tx *store.Tx, t domain.Task, c domain.Candidate, author string) error {
	if c.Review == nil || c.Review.RunID == "" {
		return domain.Fail("conflict", "缺少独立复核")
	}
	var review domain.Run
	if err := tx.Get("run", c.Review.RunID, &review); err != nil {
		return err
	}
	if review.Kind != "review" || review.State != "succeeded" || !review.Quiescent ||
		review.TaskID != t.ID || review.CandidateID != c.ID || review.Base != c.Commit || review.AuthorizationVersion != c.AuthorizationVersion ||
		review.PolicyVersion != c.PolicyVersion || review.NodeID == "" || review.NodeID == author ||
		t.ReviewNodeID != "" && review.NodeID != t.ReviewNodeID {
		return domain.Fail("conflict", "独立复核必须由非原开发节点完成")
	}
	var reviewer domain.Node
	if err := tx.Get("node", review.NodeID, &reviewer); err != nil {
		return err
	}
	if reviewer.Revoked {
		return domain.Fail("forbidden", "原复核节点已撤销")
	}
	return nil
}

func (w *Integrator) holdUnexpectedCenterMerge(ctx context.Context, c domain.Candidate) error {
	return w.Service.DB.Update(ctx, func(tx *store.Tx) error {
		var current domain.Candidate
		if err := tx.Get("candidate", c.ID, &current); err != nil {
			return err
		}
		var t domain.Task
		if err := tx.Get("task", c.TaskID, &t); err != nil {
			return err
		}
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		if !domain.NodeCenterFinalMerge(p) || current.State != "ready_to_land" || current.Commit != c.Commit ||
			!candidateAuthority(tx, t, p, current) {
			return nil
		}
		const reason = "原 PR 已在没有 Center 合并意图时被外部合并；需 Owner 核对，不能作为授权交付"
		current.State, current.Detail = "reconciling", reason
		current.Version++
		t.HoldReason = "human_decision"
		t.Version++
		if err = tx.Put("candidate", c.ID, current); err != nil {
			return err
		}
		if err = tx.Put("task", t.ID, t); err != nil {
			return err
		}
		return w.Service.audit(tx, Actor{ID: "center"}, "node_delivery.external_merge_held", c.ID, reason)
	})
}

// Only the server-persisted embedded Center identity can use the Center
// publisher in hybrid mode. Remote Runner input or a display name cannot
// select it; a previously member-owned PR needs manual reconciliation.
func localCenterCandidate(tx *store.Tx, p domain.Project, c domain.Candidate) (bool, error) {
	if !domain.NodeCenterFinalMerge(p) {
		return false, nil
	}
	var r domain.Run
	if err := tx.Get("run", c.SourceRunID, &r); err != nil {
		return false, err
	}
	var n domain.Node
	if err := tx.Get("node", r.NodeID, &n); err != nil {
		return false, err
	}
	if !n.LocalCenter {
		return false, nil
	}
	if n.Revoked || r.Kind != "implement" || r.State != "succeeded" || !r.Quiescent || r.TaskID != c.TaskID || r.PolicyVersion != c.PolicyVersion || r.AuthorizationVersion != c.AuthorizationVersion {
		return false, domain.Fail("forbidden", "Center 本地候选缺少当前授权")
	}
	var b nodeDeliveryBinding
	if err := tx.Get("node_delivery", c.TaskID, &b); err == nil {
		return false, domain.Fail("conflict", "原成员交付绑定不能自动转给 Center")
	} else if !errors.Is(err, domain.ErrNotFound) {
		return false, err
	}
	return true, nil
}
