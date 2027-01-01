package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func explicitPublicationPolicy(p domain.Project, policy domain.PublicationPolicy) error {
	switch policy.Mode {
	case "git", "github", "review_only":
	default:
		return domain.Fail("invalid_input", "请选择明确的 Git、GitHub 或仅审查模式")
	}
	p.Publication = &policy
	return domain.ValidatePublication(p)
}

// An Owner's preview is not a mutation. Confirmation recomputes the observed
// effects inside the committing transaction, including the actual candidate
// and node states. No remote I/O occurs in either transaction.
func (s *Service) PreviewPublicationTransition(ctx context.Context, a Actor, in domain.PublicationTransitionRequest, centerAdapterAvailable bool) (domain.PublicationTransitionPreview, error) {
	var out domain.PublicationTransitionPreview
	if err := owner(a); err != nil {
		return out, err
	}
	err := s.DB.View(ctx, func(tx *store.Tx) (err error) {
		out, err = publicationTransitionPreview(tx, in, centerAdapterAvailable)
		return err
	})
	return out, err
}

func (s *Service) ConfirmPublicationTransition(ctx context.Context, a Actor, key string, in domain.PublicationTransitionConfirmation, centerAdapterAvailable bool) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if !boundedText(in.Reason, 4096, true) || len(in.PreviewDigest) != 64 {
		return nil, domain.Fail("invalid_input", "需要完整的迁移预览摘要及 Owner 确认理由")
	}
	return s.mutate(ctx, a, key, "project.publication_confirm", in, func(tx *store.Tx) (any, error) {
		preview, err := publicationTransitionPreview(tx, domain.PublicationTransitionRequest{ExpectedVersion: in.ExpectedVersion, Policy: in.Policy}, centerAdapterAvailable)
		if err != nil {
			return nil, err
		}
		if preview.Digest != in.PreviewDigest {
			return nil, domain.Fail("version_conflict", "发布策略影响已变化，重新预览后确认")
		}
		if !preview.Allowed {
			return nil, domain.Fail("conflict", "仍有待停止、核对或调整的发布策略影响，不可切换")
		}
		p, err := getProject(tx)
		if err != nil {
			return nil, err
		}
		next := p
		next.Publication = &in.Policy
		if err = initializationQuietWithCandidateGate(tx, func(tx *store.Tx, p domain.Project, c domain.Candidate, _ []domain.Run) error {
			return publicationTransitionCandidateGate(tx, p, next, c)
		}); err != nil {
			return nil, err
		}
		// A candidate-specific node migration may have an active remote
		// binding even when the project is in direct Git mode.
		if err = nodeDeliveryQuiet(tx); err != nil {
			return nil, err
		}
		if domain.ReviewOnlyPublication(next) && !domain.GitHubPublication(p) {
			if err = s.freezePublicationCandidates(tx, a, p, in.Reason); err != nil {
				return nil, err
			}
		}
		next.Version++
		// Delivery transport changes do not replace code/baseline authority.
		// Old approval receipts never grant a new candidate disposition.
		if err = tx.Put("project", p.ID, next); err != nil {
			return nil, err
		}
		if err = tx.Put("publication_transition_history", fmt.Sprintf("%s_v%012d", p.ID, next.Version), struct {
			Previous domain.PublicationPolicy            `json:"previous"`
			Next     domain.PublicationPolicy            `json:"next"`
			Preview  domain.PublicationTransitionPreview `json:"preview"`
			Reason   string                              `json:"reason"`
			ActorID  string                              `json:"actor_id"`
		}{canonicalPublication(p), canonicalPublication(next), preview, in.Reason, a.ID}); err != nil {
			return nil, err
		}
		return next, s.audit(tx, a, "project.publication_transition_confirmed", p.ID, fmt.Sprintf("%s -> %s; %s", canonicalPublication(p).Mode, in.Policy.Mode, in.PreviewDigest))
	})
}

func publicationTransitionCandidateGate(tx *store.Tx, current, next domain.Project, c domain.Candidate) error {
	if c.State != "review_only" && (c.State != "ready_to_land" || domain.GitHubPublication(current) || !domain.ReviewOnlyPublication(next)) {
		return domain.Fail("busy", "待处理候选必须先安全结束或由 Owner 单独迁移")
	}
	if c.PullRequest != nil || c.NodeDelivery != nil {
		return domain.Fail("busy", "候选已有远端交付痕迹，必须先核对原交付")
	}
	var t domain.Task
	if err := tx.Get("task", c.TaskID, &t); err != nil {
		return err
	}
	if t.CurrentCandidateID != c.ID || t.State != "awaiting_integration" || t.CurrentRunID != "" ||
		(t.HoldReason != "" && t.HoldReason != "paused") || c.State == "review_only" && t.HoldReason != "paused" {
		return domain.Fail("busy", "未保持固定候选与明确停止状态")
	}
	if err := requireQuiescence(tx, t.ID); err != nil {
		return err
	}
	if err := noCandidateRemoteBindings(tx, t.ID); err != nil {
		return err
	}
	for _, sha := range []string{c.Base, c.Head, c.Main, c.Commit} {
		if _, err := gitops.ParseOID(sha); err != nil {
			return domain.Fail("conflict", "候选保全所需固定提交不完整")
		}
	}
	var source domain.Run
	if err := tx.Get("run", c.SourceRunID, &source); err != nil {
		return err
	}
	if source.TaskID != t.ID || source.Kind != "implement" || source.State != "succeeded" || !source.Quiescent ||
		source.FinishedAt == nil || !candidateSourceBaseMatches(tx, source, c) || source.Head != c.Head ||
		source.AuthorizationVersion != c.AuthorizationVersion || source.PolicyVersion != c.PolicyVersion {
		return domain.Fail("conflict", "原机固定材料缺少已停止的成功生产回执")
	}
	// A previously frozen candidate remains frozen irrespective of a
	// later transport change. Its old authorization cannot be used.
	if c.State == "review_only" {
		if c.ApprovedCommit != "" {
			return domain.Fail("conflict", "冻结候选尚有旧发布审批，不能回退策略")
		}
		return nil
	}
	if t.ApprovedVersion == 0 || c.AuthorizationVersion != t.AuthorizationVersion || c.PolicyVersion != current.PolicyVersion ||
		c.BaselineVersion != t.BaselineVersion || c.BaselineDigest != t.BaselineDigest ||
		(c.ApprovedCommit != "" && c.ApprovedCommit != c.Commit) {
		return domain.Fail("authorization_changed", "候选授权或审批已变化")
	}
	if err := goalAuthority(tx, &t, false); err != nil {
		return err
	}
	return verifiedFrozenCandidateEvidence(tx, current, t, c)
}

func verifiedFrozenCandidateEvidence(tx *store.Tx, p domain.Project, t domain.Task, c domain.Candidate) error {
	if c.CheckPlan == nil || c.CheckRunID == "" || c.Review == nil || c.Review.Verdict != "approve" || c.Review.Candidate != c.Commit || c.Review.RunID == "" ||
		c.CheckPlan.PolicyVersion != p.TestPolicyVersion || !domain.ChecksPassed(candidateChecks(p, c), c.Checks) {
		return domain.Fail("conflict", "固定候选尚缺当前检查计划与独立复核回执")
	}
	for _, item := range []struct{ id, kind string }{{c.CheckRunID, "validation"}, {c.Review.RunID, "review"}} {
		var r domain.Run
		if err := tx.Get("run", item.id, &r); err != nil {
			return err
		}
		if r.Kind != item.kind || !r.Quiescent || r.State != "succeeded" || r.FinishedAt == nil || r.TaskID != t.ID || r.CandidateID != c.ID || r.Base != c.Commit ||
			r.PolicyVersion != c.PolicyVersion || r.AuthorizationVersion != c.AuthorizationVersion {
			return domain.Fail("conflict", "固定候选检查或复核回执不一致")
		}
		if item.kind == "validation" && (r.CheckPlanDigest != c.CheckPlan.Digest || !reflect.DeepEqual(r.CheckResults, c.Checks)) {
			return domain.Fail("conflict", "候选实际检查结果与执行回执不一致")
		}
	}
	return nil
}

func noCandidateRemoteBindings(tx *store.Tx, taskID string) error {
	for _, item := range []struct {
		kind   string
		record any
	}{
		{"pull_request", new(pullRequestBinding)}, {"node_delivery", new(nodeDeliveryBinding)},
	} {
		if err := tx.Get(item.kind, taskID, item.record); err == nil {
			return domain.Fail("busy", "保留原远端交付绑定，不能推定其未发生写入")
		} else if !errors.Is(err, domain.ErrNotFound) {
			return err
		}
	}
	return nil
}

func (s *Service) freezePublicationCandidates(tx *store.Tx, a Actor, p domain.Project, reason string) error {
	candidates, err := store.List[domain.Candidate](tx, "candidate")
	if err != nil {
		return err
	}
	for _, c := range candidates {
		if c.State != "ready_to_land" {
			continue
		}
		var t domain.Task
		if err = tx.Get("task", c.TaskID, &t); err != nil {
			return err
		}
		oldC, oldTask := c, t
		// Preserve review/check/run IDs and the complete fixed materials.
		// Archive the exact old approval instead of carrying it as permission.
		if err = tx.Put("publication_frozen_candidate", fmt.Sprintf("%s_v%012d", c.ID, c.Version), oldC); err != nil {
			return err
		}
		c.State, c.ApprovedCommit, c.Detail = "review_only", "", "Owner 已确认仅审查；保留固定材料，旧发布审批不作为新授权"
		t.HoldReason = "paused"
		c.Version++
		t.Version++
		if err = tx.Put("candidate", c.ID, c); err != nil {
			return err
		}
		if err = tx.Put("task", t.ID, t); err != nil {
			return err
		}
		if err = s.audit(tx, a, "candidate.publication_frozen", c.ID, fmt.Sprintf("commit=%s old_approval=%s task_version=%d; %s", c.Commit, oldC.ApprovedCommit, oldTask.Version, strings.TrimSpace(reason))); err != nil {
			return err
		}
	}
	return nil
}
