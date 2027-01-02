package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func evidenceOnlyReview(v *domain.Review) bool {
	return v != nil && v.Verdict == "blocked" && len(v.Findings) == 0 && len(v.Issues) == 0 && v.Recovery != nil && v.Recovery.Category == "evidence_missing"
}

// A completed independent review may be retried on the same fixed code.
// This endpoint intentionally does not modify the pre-Agent material retry
// contract, cannot create a code repair or override a nonempty finding.
func RetryReviewEvidence(ctx context.Context, s *Service, a Actor, key, id string, in domain.ReviewInputRetryRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if err := domain.ValidateReviewInputRetry(in); err != nil {
		return nil, err
	}
	return s.mutate(ctx, a, key, "task.review-evidence-retry."+id, in, func(tx *store.Tx) (any, error) {
		var t domain.Task
		if err := tx.Get("task", id, &t); err != nil {
			return nil, err
		}
		if err := version(t.Version, in.ExpectedVersion); err != nil {
			return nil, err
		}
		if t.State != "awaiting_integration" || t.CurrentRunID != "" || t.ReservedSeconds != 0 || t.ApprovedVersion == 0 || t.CurrentCandidateID != in.ExpectedCandidateID ||
			(t.HoldReason != "human_decision" && t.HoldReason != "paused" && t.HoldReason != "failure_assessment") {
			return nil, domain.Fail("conflict", "需要当前已停止的原候选及人工核对状态")
		}
		if err := requireQuiescence(tx, t.ID); err != nil {
			return nil, err
		}
		if err := baselineGate(tx, nil, false); err != nil {
			return nil, err
		}
		if err := goalGate(tx, &t, false); err != nil {
			return nil, err
		}
		project, err := getProject(tx)
		if err != nil {
			return nil, err
		}
		var c domain.Candidate
		if err = tx.Get("candidate", in.ExpectedCandidateID, &c); err != nil {
			return nil, err
		}
		if err = version(c.Version, in.ExpectedCandidateVersion); err != nil {
			return nil, err
		}
		if c.Commit != in.ExpectedCommit || c.Review == nil || c.Review.RunID != in.ReviewRunID || c.Review.Verdict != "blocked" ||
			len(c.Review.Findings) > 0 || len(c.Review.Issues) > 0 || c.Review.Recovery != nil && c.Review.Recovery.Category != "evidence_missing" {
			return nil, domain.Fail("conflict", "仍有实际审查发现或不是证据缺失复审；不可跳过代码修复")
		}
		var r domain.Run
		if err = tx.Get("run", in.ReviewRunID, &r); err != nil {
			return nil, err
		}
		if !finishedReviewEvidence(r) || r.Kind != "review" || r.Generation != t.Generation || r.CandidateID != c.ID || r.Base != c.Commit ||
			!receiptMatchesTask(r, t, project) || reviewInputPreflightStopped(t, c, r) {
			return nil, domain.Fail("conflict", "需要已完成且静止的独立审查回执；启动前材料错误使用既有入口")
		}
		var receipt domain.Review
		if err = tx.Get("review_receipt", r.ID, &receipt); err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(receipt, *c.Review) {
			return nil, domain.Fail("conflict", "原始审查回执与候选不一致")
		}
		if err = retryEvidenceCandidate(tx, s, a, &t, &c, r, "paused", in.Reason); err != nil {
			return nil, err
		}
		if err = retireFailureTaskDecision(tx, s, domain.FailureAssessment{SourceTask: t, ID: "review_evidence_retry:" + r.ID}); err != nil {
			return nil, err
		}
		t.Version++
		c.Version++
		if err = tx.Put("candidate", c.ID, c); err != nil {
			return nil, err
		}
		if err = tx.Put("task", t.ID, t); err != nil {
			return nil, err
		}
		return t, nil
	})
}

// Called only in the valid completion transaction or the exact Owner action.
// The old review receipt is immutable. The retry spends one existing retry,
// never one code repair. Unchanged checks must be current and source verified.
func retryEvidenceCandidate(tx *store.Tx, s *Service, actor Actor, t *domain.Task, c *domain.Candidate, r domain.Run, hold, reason string) error {
	p, err := getProject(tx)
	if err != nil {
		return err
	}
	if t.Retries >= t.MaxRetries || taskTimeExhausted(tx, *t) {
		return domain.Fail("budget", "证据复审额度耗尽；保留原候选和评审记录")
	}
	if err = rejectedRepairSource(tx, *t, p, *c); err != nil {
		return err
	}
	if err = reviewLedgerReady(tx, t.ID, c.Commit); err != nil {
		return err
	}
	// Do not manipulate a live publication or an already approved protected C.
	if c.ApprovedCommit != "" || c.PullRequest != nil && (c.PullRequest.State != "open" || c.PullRequest.Head != c.Commit || c.PullRequest.Base != c.Main) {
		return domain.Fail("conflict", "候选发布状态或批准已变化，需要核对")
	}
	var delivery nodeDeliveryBinding
	if err = tx.Get("node_delivery", t.ID, &delivery); err == nil && delivery.Grant.CandidateID == c.ID && delivery.MergeIntentID != "" {
		return domain.Fail("conflict", "存在合并操作，不能重审")
	} else if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	evidence, err := fixedReviewEvidence(tx, *t, p, c)
	if err != nil {
		return err
	}
	if evidence == nil || evidence.Source == nil || c.CheckPlan == nil || evidence.CheckPlanDigest == "" {
		return domain.Fail("conflict", "原生产停止回执或当前检查计划无法核对；需 Center 核对固定候选")
	}
	state := "reviewing"
	if evidence.Validation == nil && c.CheckRunID == "" {
		// Older records may have retained the verified check output and Run
		// but lost the candidate's index. Only an exact unique stopped
		// receipt may restore that index; never choose between alternatives.
		id, e := historicalValidationReceipt(tx, *t, p, *c, r, *evidence.Source)
		if e != nil {
			return e
		}
		if id != "" {
			c.CheckRunID = id
			evidence, e = fixedReviewEvidence(tx, *t, p, c)
			if e != nil {
				return e
			}
			if evidence == nil || evidence.Validation == nil || evidence.Validation.ID != id {
				return domain.Fail("conflict", "历史检查回执无法重新核验")
			}
			if e = s.audit(tx, actor, "review.validation_receipt_relinked", c.ID, id); e != nil {
				return e
			}
		}
	}
	if evidence.Validation == nil {
		// A missing receipt can be recovered by the same C with the same
		// check plan. Never override known failed output/configuration checks.
		if c.CheckRunID != "" {
			var prior domain.Run
			if getErr := tx.Get("run", c.CheckRunID, &prior); getErr == nil {
				return domain.Fail("conflict", "已存在的检查回执与当前候选不一致；需明确核对")
			} else if !errors.Is(getErr, domain.ErrNotFound) {
				return getErr
			}
		}
		if len(c.Checks) > 0 && !domain.ChecksPassed(c.CheckPlan.Checks, c.Checks) {
			return domain.Fail("conflict", "有实际检查失败，不能作为单纯证据补取处理")
		}
		// Also reject any known current failed validation even without CheckRunID.
		runs, getErr := store.List[domain.Run](tx, "run")
		if getErr != nil {
			return getErr
		}
		for _, prior := range runs {
			if prior.CandidateID == c.ID && prior.Kind == "validation" && prior.Base == c.Commit && prior.CheckPlanDigest == c.CheckPlan.Digest && prior.Generation < r.Generation && prior.State == "failed" {
				return domain.Fail("conflict", "已有同候选检查失败；应补取明确的恢复方案")
			}
		}
		state = "prechecking"
		c.CheckRunID = ""
		c.Checks = nil
	}
	c.State, c.Review, c.Detail = state, nil, "固定候选证据复审（保留原回执）"
	t.Retries++
	t.HoldReason, t.CurrentRunID = hold, ""
	return s.audit(tx, actor, "review.evidence_retry", c.ID, r.ID+": "+reason)
}

// Do not reconstruct a missing validation result. Match the unchanged,
// persisted candidate check data against an exact actual historical Run.
// A nonempty existing index, conflicting receipt, uncertain stop, or
// multiple matches must never be replaced by a guessed success.
func historicalValidationReceipt(tx *store.Tx, t domain.Task, p domain.Project, c domain.Candidate, review domain.Run, source domain.ReviewRunEvidence) (string, error) {
	if c.CheckRunID != "" || c.CheckPlan == nil || !domain.ChecksPassed(c.CheckPlan.Checks, c.Checks) {
		return "", nil
	}
	runs, err := store.List[domain.Run](tx, "run")
	if err != nil {
		return "", err
	}
	found := ""
	for _, v := range runs {
		if v.Kind != "validation" || v.CandidateID != c.ID || v.Base != c.Commit || v.CheckPlanDigest != c.CheckPlan.Digest {
			continue
		}
		// Any matching candidate/plan but wrong authority, missing stop, or
		// different output is evidence of a conflict, not proof of success.
		if v.ID == "" || !receiptMatchesTask(v, t, p) || !finishedReviewEvidence(v) || v.Generation <= source.Generation || v.Generation >= review.Generation ||
			v.FinishedAt.After(review.StartedAt) || !reflect.DeepEqual(v.CheckResults, c.Checks) || !domain.ChecksPassed(c.CheckPlan.Checks, v.CheckResults) {
			return "", domain.Fail("conflict", "历史检查回执与当前候选、授权或停止证据不一致")
		}
		if found != "" {
			return "", domain.Fail("conflict", "存在多个匹配的历史检查回执，需核对原记录")
		}
		found = v.ID
	}
	return found, nil
}
