package app

import (
	"errors"
	"reflect"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// This diagnostic never reopens a verdict or allocates a Run. The legacy
// review-input and evidence retries are intentionally limited to their own
// original task authorization; a PR link is not proof of reviewer identity.
func prFixedReReviewStatus(tx *store.Tx, t domain.Task, p domain.Project, c domain.Candidate, f domain.PRFixedCandidateFence) (domain.PRFixedReReviewStatus, error) {
	out := domain.PRFixedReReviewStatus{ReviewerNodeID: t.ReviewNodeID, RetriesUsed: t.Retries, RetriesRemaining: max(0, t.MaxRetries-t.Retries)}
	blocked := func(code, message string) (domain.PRFixedReReviewStatus, error) {
		out.Code, out.Message = code, message
		return out, nil
	}
	if f.Mode != "hosted_exact_binding" {
		return blocked("content_only", "普通 Git 内容关联不证明 PR 审查权限；请使用原任务的审查流程。")
	}
	if p.Paused {
		return blocked("project_paused", "项目暂停，保留原候选和审查，不安排新复审。")
	}
	if t.CurrentRunID != "" || t.ReservedSeconds != 0 || t.State != "awaiting_integration" {
		return blocked("task_not_idle", "原任务尚未静止或不在候选核验阶段。")
	}
	if e := requireQuiescence(tx, t.ID); e != nil {
		return blocked("stop_unconfirmed", "原运行或执行树尚未确认停止。")
	}
	if c.ApprovedCommit != "" || c.State == "landing" || c.State == "reconciling" || c.State == "integrated" {
		return blocked("publication_or_approval", "存在原批准或发布中的候选；先核对原批准和发布记录。")
	}
	intents, e := store.List[domain.Intent](tx, "intent")
	if e != nil {
		return out, e
	}
	for _, i := range intents {
		if i.CandidateID == c.ID {
			return blocked("publication_intent", "存在该候选的发布意图；不得从 PR 卡重启审查。")
		}
	}
	var delivery nodeDeliveryBinding
	if e = tx.Get("node_delivery", t.ID, &delivery); e == nil && delivery.MergeIntentID != "" {
		return blocked("publication_intent", "存在原节点合并意图；先核对发布记录。")
	} else if e != nil && !errors.Is(e, domain.ErrNotFound) {
		return out, e
	}
	if t.ReviewNodeID == "" {
		return blocked("reviewer_unbound", "原任务没有明确指定复核节点。当前固定候选不能通过普通改派重置授权。")
	}
	if t.ReviewNodeID == f.OriginalNodeID {
		return blocked("same_node_self_check", "已指定的节点是原开发节点，只能作为自检。")
	}
	var n domain.Node
	if e = tx.Get("node", t.ReviewNodeID, &n); errors.Is(e, domain.ErrNotFound) {
		return blocked("reviewer_unavailable", "原复核节点不存在。")
	} else if e != nil {
		return out, e
	}
	if n.Revoked || n.DisabledNewWork || n.Draining {
		return blocked("reviewer_unavailable", "原复核节点撤销、停止新工作或正在排空；不能重新派审。")
	}
	runs, e := store.List[domain.Run](tx, "run")
	if e != nil {
		return out, e
	}
	for _, r := range runs {
		if r.NodeID == n.ID && (active(r) || !r.Quiescent && r.State == "lost") {
			return blocked("reviewer_busy", "原复核节点有在途或未确认停止的运行。")
		}
	}
	if baselineGate(tx, nil, false) != nil || goalGate(tx, &t, false) != nil {
		return blocked("authority_unavailable", "当前基线或目标授权不能核对；保留已有审查。")
	}
	if out.RetriesRemaining == 0 || taskTimeExhausted(tx, t) {
		return blocked("retry_budget", "原任务复审额度或时限已耗尽；禁止自动加额。")
	}
	if c.Review == nil || c.Review.RunID == "" {
		return blocked("no_completed_review", "未发现原已完成的审查；继续原任务的正常审查流程。")
	}
	if c.Review.Verdict != "blocked" || c.State != "rejected" {
		return blocked("verdict_not_retryable", "通过或要求修改的实质审查结论不能借 PR 复审入口重置；保留原决定。")
	}
	if t.HoldReason != "paused" && t.HoldReason != "human_decision" && t.HoldReason != "failure_assessment" {
		return blocked("review_hold_required", "原任务没有可恢复的审查阻断；不要重复安排。")
	}
	var r domain.Run
	if e = tx.Get("run", c.Review.RunID, &r); errors.Is(e, domain.ErrNotFound) {
		return blocked("review_receipt_missing", "原审查执行记录缺失。")
	} else if e != nil {
		return out, e
	}
	if r.NodeID != t.ReviewNodeID || r.Kind != "review" || r.CandidateID != c.ID || r.Base != c.Commit || r.Generation != t.Generation || !receiptMatchesTask(r, t, p) || !finishedReviewEvidence(r) {
		return blocked("review_receipt_mismatch", "原审查节点、候选、代次、授权或停止回执不一致。")
	}
	if e = rejectedRepairSource(tx, t, p, c); e != nil {
		return blocked("source_unverified", "原固定生产输入与现有授权不一致。")
	}
	if reviewInputPreflightStopped(t, c, r) {
		out.LegacyRecovery = "retry-review-input"
	} else {
		if len(c.Review.Findings) > 0 || len(c.Review.Issues) > 0 || c.Review.Recovery != nil && c.Review.Recovery.Category != "evidence_missing" {
			return blocked("code_or_other_findings", "已有实质问题或其他失败，不能使用单纯材料或证据复审。")
		}
		var receipt domain.Review
		if e = tx.Get("review_receipt", r.ID, &receipt); errors.Is(e, domain.ErrNotFound) {
			return blocked("review_receipt_missing", "缺少原完整审查回执。")
		} else if e != nil {
			return out, e
		}
		if !reflect.DeepEqual(receipt, *c.Review) {
			return blocked("review_receipt_mismatch", "原始审查回执与固定候选不一致。")
		}
		if e = reviewLedgerReady(tx, t.ID, c.Commit); e != nil {
			return blocked("unresolved_findings", "仍有未解决的实际审查发现。")
		}
		out.LegacyRecovery = "retry-review-evidence"
	}
	return blocked("independent_identity_unverified", "已有原任务的有界恢复类型，但不同主机并不能证明独立账号；当前只读 PR 关联不含可验证的复核身份及复审授权。请先核对原节点与原任务，再使用其既有恢复流程；本卡不会重置结论或安排执行。")
}
