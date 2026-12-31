package app

import (
	"errors"
	"reflect"
	"time"

	"coordica/internal/domain"
	"coordica/internal/nodedelivery"
	"coordica/internal/store"
)

type rejectedDeliveryObservation struct {
	Receipt    nodedelivery.Receipt
	RecordedAt time.Time
}

// A repair can archive the old review binding before its original node
// reconnects. The current PR binding is not a valid witness of the old head.
func (s *Service) acknowledgeHistoricalDeliveryReceipt(tx *store.Tx, a Actor, r nodedelivery.Receipt) error {
	var b nodeDeliveryBinding
	if err := tx.Get("node_delivery_history", r.Grant.DeliveryID, &b); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Fail("forbidden", "节点交付回执身份不符")
		}
		return err
	}
	if b.Phase == "failed" {
		return acknowledgeHistoricalTestReceipt(tx, r)
	}
	if handled, err := s.acknowledgeInvalidatedDeliveryObservation(tx, a, b, r); handled || err != nil {
		return err
	}
	var c domain.Candidate
	if err := tx.Get("candidate", r.Grant.CandidateID, &c); err != nil {
		return err
	}
	return s.quarantineRejectedDeliveryObservation(tx, a, c, b, r)
}

// Only an independently rejected fixed PR may drain an in-flight read-only
// observation. This never advances a phase, binds a PR, grants a merge,
// modifies a candidate, or alters the original repair assignment.
func (s *Service) quarantineRejectedDeliveryObservation(tx *store.Tx, a Actor, c domain.Candidate, b nodeDeliveryBinding, r nodedelivery.Receipt) error {
	facts := c.PullRequest
	if c.State != "rejected" || facts == nil || facts.State != "open" || (facts.CI != "failure" && facts.Review != "changes_requested") {
		return domain.Fail("forbidden", "原拒绝候选观察回执不符")
	}
	pr := b.LastReceipt
	if pr == nil || pr.PullRequest == nil || facts.Number != pr.PullRequest.Number ||
		facts.Branch != pr.PullRequest.Branch || facts.Head != pr.PullRequest.Head || facts.Base != pr.PullRequest.Base {
		return domain.Fail("forbidden", "原拒绝 PR 固定身份不符")
	}
	return s.quarantineStoppedDeliveryObservation(tx, a, c, b, r, "rejected")
}

func (s *Service) quarantineStoppedDeliveryObservation(tx *store.Tx, a Actor, c domain.Candidate, b nodeDeliveryBinding, r nodedelivery.Receipt, reason string) error {
	g := r.Grant
	last := b.LastReceipt
	if g.DeliveryID == "" || !reflect.DeepEqual(b.Grant, g) || a.NodeID != g.NodeID ||
		b.Phase != "review_wait" || b.MergeIntentID != "" || r.Stage != "review_wait" ||
		last == nil || last.Stage != "review_wait" || !reflect.DeepEqual(last.Grant, g) ||
		last.PullRequest == nil || r.PullRequest == nil || last.Evidence == nil ||
		!reflect.DeepEqual(last.Evidence, r.Evidence) || !last.Evidence.Quiescent || last.Evidence.SelfReview != "reviewed" ||
		last.Evidence.Head != g.Spec.Head || !domain.ChecksPassed(g.Checks, last.Evidence.Checks) ||
		c.ID != g.CandidateID || c.TaskID != g.TaskID ||
		c.SourceRunID != g.RunID || c.Commit != g.Spec.Head || c.Main != g.Spec.Base ||
		c.AuthorizationVersion != g.AuthorizationVersion || c.PolicyVersion != g.PolicyVersion {
		return domain.Fail("forbidden", "原拒绝候选观察回执不符")
	}
	pr := last.PullRequest
	if pr.Number < 1 || (g.Spec.Number > 0 && pr.Number != g.Spec.Number) ||
		pr.Branch != g.Spec.Branch || pr.Head != g.Spec.Head || pr.Base != g.Spec.Base ||
		r.PullRequest.Number != pr.Number || r.PullRequest.Branch != pr.Branch ||
		r.PullRequest.Head != pr.Head || r.PullRequest.Base != pr.Base ||
		(r.PullRequest.State != "open" && r.PullRequest.State != "closed") || r.PullRequest.MergeCommit != "" {
		return domain.Fail("forbidden", "原拒绝 PR 固定身份不符")
	}
	switch r.WaitReason {
	case "", "remote_permission", "branch_changed", "remote_check_pending", "network_or_operation", "timeout":
	default:
		return domain.Fail("invalid_result", "未知观察等待原因")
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
	if source.ID != g.RunID || source.TaskID != g.TaskID || source.NodeID != g.NodeID ||
		source.Generation != g.Generation || source.Kind != "implement" || source.State != "succeeded" || !source.Quiescent ||
		source.AuthorizationVersion != g.AuthorizationVersion || source.PolicyVersion != g.PolicyVersion ||
		source.Head != c.Head || source.BaselineVersion != c.BaselineVersion || source.BaselineDigest != c.BaselineDigest {
		return domain.Fail("forbidden", "原观察执行不符")
	}
	if reflect.DeepEqual(*last, r) {
		return nil
	}
	var prior rejectedDeliveryObservation
	if err = tx.Get("node_delivery_rejected_observation", g.DeliveryID, &prior); err == nil {
		if reflect.DeepEqual(prior.Receipt, r) {
			return nil
		}
		return domain.Fail("conflict", "原拒绝候选已有不同观察回执")
	} else if !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	if err = tx.Put("node_delivery_rejected_observation", g.DeliveryID, rejectedDeliveryObservation{Receipt: r, RecordedAt: s.Now()}); err != nil {
		return err
	}
	return s.audit(tx, a, "node_delivery.receipt_quarantined", g.CandidateID, reason+"; stage=review_wait")
}
