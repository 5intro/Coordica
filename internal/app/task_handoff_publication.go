package app

import (
	"context"
	"errors"
	"reflect"

	"coordica/internal/domain"
	"coordica/internal/nodedelivery"
	"coordica/internal/store"
)

// An observation is not a grant. It records the exact old branch lease and,
// where applicable, the member's stopped PR handoff. No merge or review
// permission carries into the new authorization.
type fixedHandoffPublication struct {
	Pull     *pullRequestBinding
	Delivery *nodeDeliveryBinding
}

func fixedHandoffPublicationState(tx *store.Tx, t domain.Task, c domain.Candidate, p domain.Project) (fixedHandoffPublication, error) {
	var out fixedHandoffPublication
	var b pullRequestBinding
	if err := tx.Get("pull_request", t.ID, &b); err == nil {
		if !domain.GitHubPublication(p) || b.TaskID != t.ID || b.CandidateID != c.ID || b.Head != c.Commit || b.Desired != b.Head || b.Number < 1 || b.Branch == "" {
			return out, domain.Fail("conflict", "原 PR 或分支操作尚未核对，不可交接")
		}
		out.Pull = &b
	} else if !errors.Is(err, domain.ErrNotFound) {
		return out, err
	}
	var d nodeDeliveryBinding
	if err := tx.Get("node_delivery", t.ID, &d); err == nil {
		g, last := d.Grant, d.LastReceipt
		if out.Pull == nil || d.Phase != "review_wait" || d.MergeIntentID != "" || g.DeliveryID == "" || g.TaskID != t.ID || g.CandidateID != c.ID || g.RunID != c.SourceRunID ||
			g.AuthorizationVersion != c.AuthorizationVersion || g.PolicyVersion != p.PolicyVersion || g.Spec.Head != c.Commit || g.Spec.Base != c.Main ||
			last == nil || last.Stage != "review_wait" || !reflect.DeepEqual(last.Grant, g) || last.PullRequest == nil || last.Evidence == nil ||
			!last.Evidence.Quiescent || last.Evidence.SelfReview != "reviewed" || last.Evidence.Head != c.Commit || !domain.ChecksPassed(g.Checks, last.Evidence.Checks) ||
			last.PullRequest.Number != b.Number || last.PullRequest.Head != b.Head || last.PullRequest.Branch != b.Branch || last.PullRequest.Base != c.Main ||
			last.PullRequest.State != "open" || g.Spec.Branch != b.Branch {
			return out, domain.Fail("conflict", "原成员交付未提供完整停止和固定 PR 证据，不可转派")
		}
		out.Delivery = &d
	} else if !errors.Is(err, domain.ErrNotFound) {
		return out, err
	}
	// Check every publication intent on this task, not just current candidate.
	all, err := store.List[domain.Intent](tx, "intent")
	if err != nil {
		return out, err
	}
	for _, i := range all {
		if i.State != "dispatching" && i.State != "unknown" {
			continue
		}
		var prior domain.Candidate
		if err = tx.Get("candidate", i.CandidateID, &prior); err != nil {
			return out, err
		}
		if prior.TaskID == t.ID {
			return out, domain.Fail("conflict", "本任务仍有未核对的发布或合并操作")
		}
	}
	return out, nil
}

func (w *Integrator) verifyFixedHandoffPR(ctx context.Context, t domain.Task, c domain.Candidate, p domain.Project, latest string, old fixedHandoffPublication) error {
	if old.Pull == nil {
		return nil
	}
	if w.PullRequests == nil {
		return domain.Fail("conflict", "缺少原 PR 的可信远端核对，保留原候选")
	}
	spec := pullSpec(p, t, c, *old.Pull)
	facts, err := w.PullRequests.Inspect(ctx, spec)
	if err != nil || facts.Number != spec.Number || facts.Branch != spec.Branch || facts.Head != spec.Head || facts.Base != latest ||
		facts.State != "open" || facts.MergeCommit != "" {
		return domain.Fail("conflict", "原 PR 已变化、关闭、合并或无法核实；保留原候选，等待 Owner 核对")
	}
	return nil
}

func archiveFixedHandoffPublication(tx *store.Tx, c domain.Candidate, old fixedHandoffPublication) error {
	if old.Delivery == nil {
		return nil
	}
	// Store the immutable receipt before deleting the current binding. Late
	// read-only observations follow the historical path, not a fresh grant.
	if err := preserveInvalidatedDeliveryWitness(tx, c); err != nil {
		return err
	}
	var witness invalidatedDeliveryWitness
	if err := tx.Get("node_delivery_invalidated_witness", old.Delivery.Grant.DeliveryID, &witness); err != nil {
		return domain.Fail("conflict", "无法保存原成员 PR 停止凭据")
	}
	if !reflect.DeepEqual(witness.Grant, old.Delivery.Grant) {
		return domain.Fail("conflict", "原交付凭据发生变化")
	}
	if err := tx.Put("node_delivery_history", old.Delivery.Grant.DeliveryID, *old.Delivery); err != nil {
		return err
	}
	return tx.Delete("node_delivery", c.TaskID)
}

// Only an explicit fixed handoff may adopt a previously settled PR when no
// current member grant exists. Preserve its original CAS head and number.
func fixedHandoffDeliveryLease(tx *store.Tx, g nodedelivery.Grant, prior pullRequestBinding) (bool, error) {
	var h fixedHandoffInput
	if err := tx.Get("task_fixed_handoff_input", g.TaskID, &h); errors.Is(err, domain.ErrNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	r := h.Receipt
	if h.Publication.Pull == nil || r.ToNodeID != g.NodeID || r.AuthorizationVersion != g.AuthorizationVersion || h.Before.ID != g.TaskID ||
		prior.CandidateID != r.CandidateID || prior.Head != r.Commit || prior.Desired != prior.Head || prior.Number != h.Publication.Pull.Number || prior.Branch != g.Spec.Branch ||
		prior.ReviewState == "success" || prior.DesiredReview == "success" {
		return false, nil
	}
	return true, nil
}

func fixedHandoffReviewPending(tx *store.Tx, taskID string) (bool, error) {
	var b pullRequestBinding
	if err := tx.Get("pull_request", taskID, &b); err == nil {
		if b.ReviewState == "success" || b.DesiredReview == "success" {
			return true, nil
		}
	} else if !errors.Is(err, domain.ErrNotFound) {
		return false, err
	}
	revocations, err := store.List[pullReviewRevocation](tx, "pull_review_revocation")
	if err != nil {
		return false, err
	}
	for _, r := range revocations {
		if r.TaskID == taskID {
			return true, nil
		}
	}
	return false, nil
}
