package app

import (
	"errors"
	"reflect"

	"coordica/internal/domain"
	"coordica/internal/nodedelivery"
	"coordica/internal/store"
)

// A genuine Center invalidation can clear the SHA/base of a candidate that
// still has an outstanding read-only PR observation. Preserve only immutable
// original facts before clearing them. This witness is not an active grant.
type invalidatedDeliveryWitness struct {
	Grant     nodedelivery.Grant
	Candidate domain.Candidate
}

// Called only within a candidate invalidation transaction before destroying
// its fixed facts. The previous accepted PR binding is the original witness,
// not newly supplied receipt data or the current remote base.
func preserveInvalidatedDeliveryWitness(tx *store.Tx, c domain.Candidate) error {
	if c.Commit == "" || c.Main == "" {
		return nil
	}
	var b nodeDeliveryBinding
	if err := tx.Get("node_delivery", c.TaskID, &b); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		return err
	}
	g := b.Grant
	last := b.LastReceipt
	if g.DeliveryID == "" || b.Phase != "review_wait" || b.MergeIntentID != "" ||
		c.ID != g.CandidateID || c.TaskID != g.TaskID || c.SourceRunID != g.RunID ||
		c.Commit != g.Spec.Head || c.Main != g.Spec.Base || c.AuthorizationVersion != g.AuthorizationVersion || c.PolicyVersion != g.PolicyVersion ||
		last == nil || last.Stage != "review_wait" || !reflect.DeepEqual(last.Grant, g) || last.PullRequest == nil || last.Evidence == nil ||
		!last.Evidence.Quiescent || last.Evidence.SelfReview != "reviewed" || last.Evidence.Head != g.Spec.Head ||
		!domain.ChecksPassed(g.Checks, last.Evidence.Checks) {
		return nil
	}
	var pr pullRequestBinding
	if err := tx.Get("pull_request", g.TaskID, &pr); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		return err
	}
	if pr.Number != last.PullRequest.Number || pr.Number < 1 || pr.CandidateID != g.CandidateID ||
		pr.Head != g.Spec.Head || pr.Desired != g.Spec.Head || pr.Branch != g.Spec.Branch ||
		last.PullRequest.Branch != pr.Branch || last.PullRequest.Head != pr.Head || last.PullRequest.Base != g.Spec.Base {
		return nil
	}
	// Store only candidate identity and original source/lease facts.
	fixed := domain.Candidate{ID: c.ID, TaskID: c.TaskID, SourceRunID: c.SourceRunID, Commit: c.Commit, Main: c.Main, Head: c.Head,
		AuthorizationVersion: c.AuthorizationVersion, PolicyVersion: c.PolicyVersion, BaselineVersion: c.BaselineVersion, BaselineDigest: c.BaselineDigest}
	witness := invalidatedDeliveryWitness{Grant: g, Candidate: fixed}
	var prior invalidatedDeliveryWitness
	if err := tx.Get("node_delivery_invalidated_witness", g.DeliveryID, &prior); err == nil {
		if reflect.DeepEqual(prior, witness) {
			return nil
		}
		return domain.Fail("conflict", "原失效候选固定凭据不符")
	} else if !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	return tx.Put("node_delivery_invalidated_witness", g.DeliveryID, witness)
}

func (s *Service) acknowledgeInvalidatedDeliveryObservation(tx *store.Tx, a Actor, b nodeDeliveryBinding, r nodedelivery.Receipt) (bool, error) {
	var witness invalidatedDeliveryWitness
	if err := tx.Get("node_delivery_invalidated_witness", r.Grant.DeliveryID, &witness); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return false, nil
		}
		return true, err
	}
	if !reflect.DeepEqual(witness.Grant, b.Grant) || !reflect.DeepEqual(witness.Grant, r.Grant) {
		return true, domain.Fail("forbidden", "原失效候选观察回执身份不符")
	}
	return true, s.quarantineStoppedDeliveryObservation(tx, a, witness.Candidate, b, r, "invalidated")
}
