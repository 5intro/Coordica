package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

const prFixedReviewIntentKind = "pr_fixed_review_intent"
const prFixedReviewIntentHistoryKind = "pr_fixed_review_intent_history"

// An Owner-requested review consideration only. No consumer may turn this
// intent into an assignment, review verdict or repository operation.
type PRFixedReviewIntentFence struct {
	Link                       domain.PRFixedCandidateFence `json:"link"`
	LinkReceiptID              string                       `json:"link_receipt_id"`
	ConfigVersion              int64                        `json:"config_version"`
	CheckPlanDigest            string                       `json:"check_plan_digest"`
	ValidationRunID            string                       `json:"validation_run_id"`
	ReviewerNodeID             string                       `json:"reviewer_node_id"`
	ReviewerNodeVersion        int64                        `json:"reviewer_node_version"`
	Tool                       string                       `json:"tool"`
	ProducerAccountID          int64                        `json:"producer_account_id,omitempty"`
	ReviewerAccountID          int64                        `json:"reviewer_account_id,omitempty"`
	ProducerAssociationVersion int64                        `json:"producer_association_version,omitempty"`
	ReviewerAssociationVersion int64                        `json:"reviewer_association_version,omitempty"`
	ProducerObservationID      string                       `json:"producer_observation_id,omitempty"`
	ReviewerObservationID      string                       `json:"reviewer_observation_id,omitempty"`
	RouteState                 string                       `json:"route_state"`
	IdentityState              string                       `json:"identity_state"`
}
type PRFixedReviewIntentRecord struct {
	ID           string                   `json:"id"`
	Version      int64                    `json:"version"`
	Fence        PRFixedReviewIntentFence `json:"fence"`
	OwnerActorID string                   `json:"owner_actor_id"`
	Reason       string                   `json:"reason"`
	CreatedAt    time.Time                `json:"created_at"`
	ExpiresAt    time.Time                `json:"expires_at"`
	State        string                   `json:"state"`
}
type PRFixedReviewIntentStatus struct {
	State                        string                     `json:"state"`
	Reason                       string                     `json:"reason"`
	Proposed                     *PRFixedReviewIntentFence  `json:"proposed,omitempty"`
	Existing                     *PRFixedReviewIntentRecord `json:"existing,omitempty"`
	IntentCurrent                bool                       `json:"intent_current"`
	IndependentExecutionVerified bool                       `json:"independent_execution_verified"` // never true
}
type PRFixedReviewIntentRequest struct {
	ExpectedVersion int64                    `json:"expected_version"`
	Expected        PRFixedReviewIntentFence `json:"expected"`
	Reason          string                   `json:"reason"`
}

func (w *PRInspection) fixedReviewIntentStatus(tx *store.Tx, id, node string) (out PRFixedReviewIntentStatus, err error) {
	blocked := func(code, message string) (PRFixedReviewIntentStatus, error) {
		out.State, out.Reason = code, message
		return out, nil
	}
	p, cfg, card, e := readPRReviewCard(tx, id)
	if e != nil {
		return out, e
	}
	var prior PRFixedReviewIntentRecord
	if e = tx.Get(prFixedReviewIntentKind, id, &prior); e == nil {
		out.Existing = &prior
	} else if !errors.Is(e, domain.ErrNotFound) {
		return out, e
	}
	link, e := w.fixedCandidateLink(tx, id)
	if e != nil {
		return out, e
	}
	if link.State != "linked" || link.Proposed == nil || link.Confirmed == nil || link.Proposed.Mode != "hosted_exact_binding" || !prReviewObservationCurrent(p, cfg, card, w.Service.Now()) {
		return blocked("fixed_link_required", "需先确认当前固定候选及最新 PR 比较；内容关联不能授权复核。")
	}
	f := *link.Proposed
	var t domain.Task
	var c domain.Candidate
	if e = tx.Get("task", f.TaskID, &t); e != nil {
		return out, e
	}
	if e = tx.Get("candidate", f.CandidateID, &c); e != nil {
		return out, e
	}
	if !candidateAuthority(tx, t, p, c) || baselineGate(tx, nil, false) != nil || t.CurrentRunID != "" || t.ReservedSeconds != 0 || t.State != "awaiting_integration" || c.State != "reviewing" || c.Review != nil || c.ApprovedCommit != "" {
		return blocked("existing_task_gate", "原任务和候选尚不允许首次只读复核；不要覆盖已有审查或者原发布记录。")
	}
	if requireQuiescence(tx, t.ID) != nil {
		return blocked("stop_unconfirmed", "原执行尚未确认停止。")
	}
	intents, e := store.List[domain.Intent](tx, "intent")
	if e != nil {
		return out, e
	}
	for _, i := range intents {
		if i.CandidateID == c.ID {
			return blocked("publication_intent", "存在固定候选发布意图，先核对原发布。")
		}
	}
	var delivery nodeDeliveryBinding
	if e = tx.Get("node_delivery", t.ID, &delivery); e == nil && delivery.MergeIntentID != "" {
		return blocked("publication_intent", "存在原节点合并意图。")
	} else if e != nil && !errors.Is(e, domain.ErrNotFound) {
		return out, e
	}
	ev, e := fixedReviewEvidence(tx, t, p, &c)
	if e != nil {
		return out, e
	}
	if ev == nil || ev.Source == nil || ev.Validation == nil || ev.CheckPlanDigest == "" {
		return blocked("validation_evidence_missing", "原生产停止及固定候选验证证据不足。")
	}
	grant, _, e := executionGrant(tx, t, "review")
	if e != nil {
		return out, e
	}
	if grant <= 0 || taskTimeSpent(tx, t) {
		return blocked("review_budget", "原任务复核时限不足。")
	}
	if !domain.ChatIdentifier.MatchString(node) || node == f.OriginalNodeID {
		return blocked("same_or_unknown_node", "请选择已注册且不同于原开发节点的复核主机。")
	}
	var n domain.Node
	if e = tx.Get("node", node, &n); errors.Is(e, domain.ErrNotFound) {
		return blocked("reviewer_unavailable", "复核节点不存在。")
	} else if e != nil {
		return out, e
	}
	if n.ID != node || n.Revoked || n.DisabledNewWork || n.Draining || n.Capacity <= 0 || n.LastSeen.IsZero() || w.Service.Now().Before(n.LastSeen) || w.Service.Now().Sub(n.LastSeen) > 2*w.Service.Lease {
		return blocked("reviewer_unavailable", "复核节点离线、撤销或停止新工作。")
	}
	runs, e := store.List[domain.Run](tx, "run")
	if e != nil {
		return out, e
	}
	for _, r := range runs {
		if r.NodeID == node && (active(r) || r.State == "lost" && !r.Quiescent) {
			return blocked("reviewer_busy", "复核节点存在活动或未停止执行。")
		}
	}
	settings, e := automation(tx)
	if e != nil {
		return out, e
	}
	tool := ""
	for _, cap := range n.Capabilities {
		_, _, valid := taskExecution(n, cap.Tool, settings)
		if cap.Review && cap.ReadOnly && available(n.Capabilities, cap.Tool) && nodeAllows(n, cap.Tool, "review") && executionPreflightReady(n, cap.Tool, "review") && valid {
			tool = cap.Tool
			break
		}
	}
	if tool == "" {
		return blocked("reviewer_capability", "复核角色没有可用的只读能力及预检。")
	}
	proposed := PRFixedReviewIntentFence{Link: f, LinkReceiptID: link.Confirmed.ID, ConfigVersion: cfg.Version, CheckPlanDigest: ev.CheckPlanDigest, ValidationRunID: ev.Validation.ID, ReviewerNodeID: node, ReviewerNodeVersion: n.Version, Tool: tool, RouteState: "candidate_scoped_route_not_implemented", IdentityState: "actual_execution_identity_unverified"}
	if t.ReviewNodeID == node {
		proposed.RouteState = "existing_prebound_route_only"
	}
	producer, e := w.principalLedgerStatus(tx, p, cfg, f.OriginalNodeID, id)
	if e != nil {
		return out, e
	}
	reviewer, e := w.principalLedgerStatus(tx, p, cfg, node, "")
	if e != nil {
		return out, e
	}
	if producer.CurrentObservation != nil {
		proposed.ProducerAccountID = producer.CurrentObservation.AccountID
		proposed.ProducerObservationID = producer.CurrentObservation.ReceiptID
	}
	if reviewer.CurrentObservation != nil {
		proposed.ReviewerAccountID = reviewer.CurrentObservation.AccountID
		proposed.ReviewerObservationID = reviewer.CurrentObservation.ReceiptID
	}
	if producer.Existing != nil {
		proposed.ProducerAssociationVersion = producer.Existing.Binding.Version
	}
	if reviewer.Existing != nil {
		proposed.ReviewerAssociationVersion = reviewer.Existing.Binding.Version
	}
	if proposed.ProducerAccountID > 0 && proposed.ProducerAccountID == proposed.ReviewerAccountID {
		return blocked("same_observed_account", "两个节点当前观察到同一账号；只能自检或转人工。")
	}
	if proposed.ReviewerAccountID > 0 && proposed.ReviewerAccountID == card.Summary.AuthorID {
		return blocked("same_observed_account", "复核节点观察账号与 PR 作者相同；不能声称独立复核。")
	}
	if producer.State == "owner_binding_matches_observation" && reviewer.State == "owner_binding_matches_observation" && proposed.ProducerAccountID > 0 && proposed.ReviewerAccountID > 0 {
		proposed.IdentityState = "distinct_owner_bound_accounts_observed_only"
	}
	out.Proposed = &proposed
	out.State, out.Reason = "intent_only", "可记录 Owner 的复核考虑事项；当前缺少可验证的实际审查执行账号及候选级路由授权。本请求不派单或追加权限，请继续使用原任务的既有授权流程。"
	if out.Existing != nil && w.Service.Now().Before(out.Existing.ExpiresAt) && reflect.DeepEqual(out.Existing.Fence, proposed) {
		out.IntentCurrent = true
	}
	return out, nil
}
func (w *PRInspection) FixedReviewIntentStatus(ctx context.Context, a Actor, id, node string) (out PRFixedReviewIntentStatus, err error) {
	if err = owner(a); err != nil {
		return
	}
	err = w.Service.DB.View(ctx, func(tx *store.Tx) error { var e error; out, e = w.fixedReviewIntentStatus(tx, id, node); return e })
	return
}
func (w *PRInspection) RecordFixedReviewIntent(ctx context.Context, a Actor, key, id string, in PRFixedReviewIntentRequest) (json.RawMessage, error) {
	if e := owner(a); e != nil {
		return nil, e
	}
	if !reasonValid(in.Reason) || in.ExpectedVersion < 0 {
		return nil, domain.Fail("invalid_input", "需要明确复核考虑原因及当前记录版本")
	}
	check := func(tx *store.Tx) error {
		out, e := w.fixedReviewIntentStatus(tx, id, in.Expected.ReviewerNodeID)
		if e != nil {
			return e
		}
		if out.Proposed == nil || !reflect.DeepEqual(*out.Proposed, in.Expected) {
			return domain.Fail("conflict", "固定候选、节点、账号或审查准备状态已变化，重新核对")
		}
		return nil
	}
	return mutateRecord(ctx, w.Service, a, key, "pr_inspection.fixed_review_intent."+id, in, check, func(tx *store.Tx) (any, error) {
		out, e := w.fixedReviewIntentStatus(tx, id, in.Expected.ReviewerNodeID)
		if e != nil {
			return nil, e
		}
		if out.Proposed == nil || !reflect.DeepEqual(*out.Proposed, in.Expected) {
			return nil, domain.Fail("conflict", "复核准备状态已变化")
		}
		version := int64(0)
		if out.Existing != nil {
			version = out.Existing.Version
			if out.IntentCurrent {
				return nil, domain.Fail("conflict", "已有同一请求；请查看原记录")
			}
			if w.Service.Now().Before(out.Existing.ExpiresAt) && out.Existing.Fence.Link.CandidateID == in.Expected.Link.CandidateID {
				return nil, domain.Fail("conflict", "原固定候选已有未到期的考虑记录，请先等待其过期")
			}
		}
		if version != in.ExpectedVersion {
			return nil, domain.Fail("version_conflict", "复核考虑记录版本已变化")
		}
		now := w.Service.Now()
		rec := PRFixedReviewIntentRecord{ID: "prreviewintent_" + Hash(fmt.Sprintf("%s/%d", id, version+1)), Version: version + 1, Fence: *out.Proposed, OwnerActorID: a.ID, Reason: reviewText(in.Reason, 1000), CreatedAt: now, ExpiresAt: now.Add(15 * time.Minute), State: "recorded_not_dispatched"}
		if e = tx.Put(prFixedReviewIntentHistoryKind, rec.ID, rec); e != nil {
			return nil, e
		}
		if e = tx.Put(prFixedReviewIntentKind, id, rec); e != nil {
			return nil, e
		}
		if e = w.Service.audit(tx, a, "pr_inspection.fixed_review_intent", id, "Owner recorded read-only review consideration only; no execution granted"); e != nil {
			return nil, e
		}
		return rec, nil
	})
}
