package app

import (
	"errors"
	"reflect"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/nodedelivery"
	"coordica/internal/store"
)

// Cancelled receipt quarantine is distinct from the live delivery binding.
// It records only what the original node reported, never a remote fact,
// authorization, quiescence decision, or completion of a publication.
type cancelledDeliveryReceipt struct {
	Receipt    nodedelivery.Receipt
	RecordedAt time.Time
}

func cancelledReceiptStageAllowed(phase string, r nodedelivery.Receipt) bool {
	switch phase {
	case "test":
		return r.Stage == "test_failed" || r.Stage == "branch_pending"
	case "branch":
		return r.Stage == "pr_pending" || r.Stage == "branch_pending" && r.WaitReason != ""
	case "pr":
		return r.Stage == "review_wait" || r.Stage == "pr_pending" && r.WaitReason != ""
	case "review_wait":
		return r.Stage == "review_wait"
	case "merge":
		return r.Stage == "review_wait" || r.Stage == "merge_pending" || r.Stage == "merged"
	default:
		return false
	}
}

// Called only after exact persisted-grant, authenticated-node, canonical
// evidence and PR-shape checks in ReceiveNodeDelivery. A cancelled task cannot
// pass the normal live contract, even though the original node still has a
// pending receipt for an operation authorized before cancellation.
func (s *Service) quarantineCancelledDelivery(tx *store.Tx, a Actor, t domain.Task, c domain.Candidate, b nodeDeliveryBinding, r nodedelivery.Receipt) error {
	g := r.Grant
	if t.State != "cancelled" || g.DeliveryID == "" || t.ID != g.TaskID || a.NodeID != g.NodeID || !reflect.DeepEqual(b.Grant, g) ||
		c.ID != g.CandidateID || c.TaskID != g.TaskID || c.SourceRunID != g.RunID || c.Commit != g.Spec.Head || c.Main != g.Spec.Base ||
		c.AuthorizationVersion != g.AuthorizationVersion || c.PolicyVersion != g.PolicyVersion ||
		(t.CurrentCandidateID != "" && t.CurrentCandidateID != g.CandidateID) {
		return domain.Fail("forbidden", "取消交付回执与原固定候选不符")
	}
	p, err := getProject(tx)
	if err != nil {
		return err
	}
	if p.ID != g.ProjectID {
		return domain.Fail("forbidden", "原项目不符")
	}
	var source domain.Run
	if err = tx.Get("run", g.RunID, &source); err != nil {
		return err
	}
	if source.ID != g.RunID || source.TaskID != g.TaskID || source.NodeID != g.NodeID || source.Generation != g.Generation ||
		source.Kind != "implement" || source.State != "succeeded" || !source.Quiescent || source.AuthorizationVersion != g.AuthorizationVersion ||
		source.PolicyVersion != g.PolicyVersion || source.Head != c.Head || source.BaselineVersion != c.BaselineVersion || source.BaselineDigest != c.BaselineDigest {
		return domain.Fail("forbidden", "取消交付回执与原执行不符")
	}
	if _, err = gitops.ParseOID(g.Spec.Head); err != nil {
		return err
	}
	if _, err = gitops.ParseOID(g.Spec.Base); err != nil {
		return err
	}
	var prior cancelledDeliveryReceipt
	if err = tx.Get("node_delivery_quarantine", g.DeliveryID, &prior); err == nil {
		if reflect.DeepEqual(prior.Receipt, r) {
			return nil
		}
		return domain.Fail("conflict", "取消交付已有不同回执，需核对原记录")
	} else if !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	if !cancelledReceiptStageAllowed(b.Phase, r) {
		return domain.Fail("conflict", "取消交付回执阶段与原记录不符")
	}
	if b.Phase == "merge" {
		// Merely recording a reported merge must not resolve the prior actual
		// intent. Require its original immutable identity; the Center retains the
		// existing independent remote observation and reconciliation path.
		var intent domain.Intent
		if b.MergeIntentID == "" || r.PullRequest == nil {
			return domain.Fail("conflict", "原合并意图缺失")
		}
		if err = tx.Get("intent", b.MergeIntentID, &intent); err != nil {
			return err
		}
		if intent.CandidateID != g.CandidateID || intent.Expected != g.Spec.Base || intent.Desired != g.Spec.Head || intent.PublicationMode != "github" || intent.PullRequestNumber != r.PullRequest.Number {
			return domain.Fail("conflict", "取消交付合并回执与原意图不符")
		}
	}
	historical := cancelledDeliveryReceipt{Receipt: r, RecordedAt: s.Now()}
	if err = tx.Put("node_delivery_quarantine", g.DeliveryID, historical); err != nil {
		return err
	}
	return s.audit(tx, a, "node_delivery.receipt_quarantined", g.CandidateID, "cancelled; stage="+r.Stage)
}
