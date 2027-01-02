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

const prFixedLinkKind = "pr_fixed_candidate_link"
const prFixedLinkHistoryKind = "pr_fixed_candidate_link_history"

func (w *PRInspection) FixedCandidateLink(ctx context.Context, a Actor, id string) (out domain.PRFixedCandidateLinkStatus, err error) {
	if err = owner(a); err != nil {
		return
	}
	err = w.Service.DB.View(ctx, func(tx *store.Tx) error {
		var e error
		out, e = w.fixedCandidateLink(tx, id)
		return e
	})
	return
}

func (w *PRInspection) fixedCandidateLink(tx *store.Tx, id string) (out domain.PRFixedCandidateLinkStatus, err error) {
	var card domain.PRInspectionCard
	if err = tx.Get(prInspectionCardKind, id, &card); err != nil {
		return
	}
	p, e := getProject(tx)
	if e != nil {
		return out, e
	}
	cfg, e := readPRInspectionConfig(tx, p)
	if e != nil {
		return out, e
	}
	repo, e := domain.GitHubRepository(p.RepositoryURL)
	q := card.Summary
	if e != nil || card.ProjectID != p.ID || cfg.RepositoryID <= 0 || q.RepositoryID != cfg.RepositoryID ||
		!strings.EqualFold(repo, cfg.Repository) || card.ID != prCardID(p.ID, q.RepositoryID, q.Number) ||
		q.Number <= 0 || q.BaseBranch != p.TargetBranch ||
		!strings.EqualFold(q.URL, fmt.Sprintf("https://github.com/%s/pull/%d", repo, q.Number)) {
		return out, domain.Fail("conflict", "巡检卡不属于当前明确配置的仓库与目标分支")
	}
	var prior domain.PRFixedCandidateLinkReceipt
	if e = tx.Get(prFixedLinkKind, id, &prior); e == nil {
		out.Confirmed = &prior
	} else if !errors.Is(e, domain.ErrNotFound) {
		return out, e
	}
	unavailable := func(reason, detail string) (domain.PRFixedCandidateLinkStatus, error) {
		out.State, out.Reason = reason, detail
		if out.Confirmed != nil {
			out.State = "stale"
		}
		return out, nil
	}
	if card.Binding == nil || card.Binding.TaskID == "" || card.Binding.NodeID == "" {
		return unavailable("unbound", "先由 Owner 明确绑定既有任务及其主责节点。")
	}
	if !cfg.Enabled || cfg.FailureCode != "" || card.EvidenceFailure != "" || card.LatestRound == nil ||
		card.LatestRound.Source != "center" || card.LatestRound.Head != q.Head || card.LatestRound.Base != q.Base || card.LatestRound.ObservedAt.IsZero() ||
		q.State != "open" || q.Draft || q.Head == "" || q.Base == "" {
		return unavailable("unverified", "需要当前开放、非草稿 PR 的完整且一致的最新输入证据。")
	}
	if _, e := gitops.ParseOID(q.Head); e != nil {
		return unavailable("unverified", "PR 提交标识不合法。")
	}
	if _, e := gitops.ParseOID(q.Base); e != nil {
		return unavailable("unverified", "PR 基线标识不合法。")
	}
	var t domain.Task
	if e = tx.Get("task", card.Binding.TaskID, &t); errors.Is(e, domain.ErrNotFound) {
		return unavailable("unverified", "原任务不存在；不能从 PR 自动创建或重建任务。")
	} else if e != nil {
		return out, e
	}
	node, e := developmentNode(tx, t)
	if e != nil {
		return out, e
	}
	if node == "" || node != card.Binding.NodeID || t.CurrentCandidateID == "" || t.ApprovedVersion < 1 || t.AuthorizationVersion < 1 || validShareNode(tx, node) != nil {
		return unavailable("unverified", "原任务未绑定当前固定候选、主责节点或有效授权。")
	}
	var c domain.Candidate
	if e = tx.Get("candidate", t.CurrentCandidateID, &c); errors.Is(e, domain.ErrNotFound) {
		return unavailable("unverified", "固定候选记录缺失；不得从主干代替。")
	} else if e != nil {
		return out, e
	}
	if c.ID != t.CurrentCandidateID || c.TaskID != t.ID || c.Commit != q.Head || c.Main != q.Base ||
		c.AuthorizationVersion != t.AuthorizationVersion || c.PolicyVersion != p.PolicyVersion ||
		c.BaselineVersion != t.BaselineVersion || c.BaselineDigest != t.BaselineDigest || t.State == "cancelled" || t.State == "integrated" || goalAuthority(tx, &t, false) != nil {
		return unavailable("unverified", "候选、当前授权或所观察 PR 的固定 head/base 不一致；保留原材料。")
	}
	if _, found, err := readCandidateMigration(tx, c.TaskID); err != nil || found {
		return unavailable("unverified", "交付迁移中的候选应先使用原迁移核对入口。")
	}
	var r domain.Run
	if e = tx.Get("run", c.SourceRunID, &r); errors.Is(e, domain.ErrNotFound) {
		return unavailable("unverified", "缺少原执行回执。")
	} else if e != nil {
		return out, e
	}
	if r.ID != c.SourceRunID || r.ID == "" || r.NodeID != node || r.Kind != "implement" ||
		r.Head != c.Head || r.Generation < 1 || !receiptMatchesTask(r, t, p) || !finishedReviewEvidence(r) ||
		!candidateSourceBaseMatches(tx, r, c) {
		return unavailable("unverified", "原执行身份、代次停止回执或冻结输入不一致；先核对原候选证据。")
	}
	mode := "ordinary_git_content_only"
	if domain.GitHubPublication(p) {
		// A matching SHA alone never proves this PR is the managed publication.
		var b pullRequestBinding
		if e = tx.Get("pull_request", t.ID, &b); errors.Is(e, domain.ErrNotFound) {
			return unavailable("unverified", "缺少原任务的正式 PR 交付绑定；不能继承其审查或返修。")
		} else if e != nil {
			return out, e
		}
		if c.PullRequest == nil || q.HeadRepositoryID != cfg.RepositoryID ||
			b.TaskID != t.ID || b.CandidateID != c.ID || b.Number != q.Number || b.Branch != q.HeadBranch ||
			b.Head != c.Commit || b.Desired != b.Head || c.PullRequest.Number != q.Number ||
			c.PullRequest.Head != c.Commit || c.PullRequest.Base != c.Main ||
			c.PullRequest.Branch != q.HeadBranch || c.PullRequest.State != "open" {
			return unavailable("unverified", "当前固定候选与实际 PR 交付记录无法逐项核对；不能按同名分支推断。")
		}
		mode = "hosted_exact_binding"
	}
	f := domain.PRFixedCandidateFence{CardID: card.ID, CardVersion: card.Version, ProjectID: p.ID, ProjectPolicyVersion: p.PolicyVersion,
		RepositoryID: q.RepositoryID, Number: q.Number, Head: q.Head, Base: q.Base, HeadBranch: q.HeadBranch, BaseBranch: q.BaseBranch,
		TaskID: t.ID, TaskVersion: t.Version, AuthorizationVersion: t.AuthorizationVersion, CandidateID: c.ID, CandidateVersion: c.Version,
		SourceRunID: r.ID, SourceRunVersion: r.Version, OriginalNodeID: node, BindingAt: card.Binding.At, Mode: mode}
	out.Proposed = &f
	out.State, out.Reason = "linkable", "可明确确认只读关联；不会批准、派发、返修、执行测试、推送或合并。"
	if out.Confirmed != nil {
		prev := out.Confirmed.Fence
		prev.CardVersion = f.CardVersion // polling metadata alone changes no authority.
		if reflect.DeepEqual(prev, f) {
			out.State, out.Reason = "linked", "已核对当前固定输入。只可转到原任务使用既有独立授权流程。"
			rr, e := prFixedReReviewStatus(tx, t, p, c, f)
			if e != nil {
				return out, e
			}
			out.ReReview = &rr

			if mode == "hosted_exact_binding" {
				decision, e := repairDecision(tx, t, p, w.Service.Now())
				if e != nil {
					return out, e
				}
				if decision != nil {
					out.RepairReason, out.RepairMessage = decision.Reason, decision.Message
				}
			}
		} else {
			out.State, out.Reason = "stale", "固定输入或任务授权版本已变化；保存旧关联历史并重新确认。"
		}
	}
	if !candidateAuthority(tx, t, p, c) {
		out.Reason += " 当前执行门禁未满足，请在原任务页面查看阻断和授权；关联不改变这些门禁。"
	}
	if mode == "ordinary_git_content_only" {
		out.Reason += "普通 Git 模式仅证明内容对应，不赋予 PR 归属、审查返修或发布权限。"
	}
	return out, nil
}

func (w *PRInspection) ConfirmFixedCandidateLink(ctx context.Context, a Actor, key, id string, in domain.PRFixedCandidateLinkRequest) (json.RawMessage, error) {
	if e := owner(a); e != nil {
		return nil, e
	}
	return w.Service.mutate(ctx, a, key, "pr_inspection.fixed_link."+id, in, func(tx *store.Tx) (any, error) {
		status, e := w.fixedCandidateLink(tx, id)
		if e != nil {
			return nil, e
		}
		if status.Proposed == nil || !reflect.DeepEqual(*status.Proposed, in.Expected) {
			return nil, domain.Fail("conflict", "当前 PR、任务、候选或授权已变化，重新核对后确认。")
		}
		if status.State == "linked" && status.Confirmed != nil {
			return status.Confirmed, nil
		}
		raw, e := json.Marshal(*status.Proposed)
		if e != nil {
			return nil, e
		}
		rec := domain.PRFixedCandidateLinkReceipt{ID: "prlink_" + Hash(string(raw)), Fence: *status.Proposed, Actor: a.ID, ConfirmedAt: w.Service.Now()}
		if e = tx.Put(prFixedLinkHistoryKind, rec.ID, rec); e != nil {
			return nil, e
		}
		if e = tx.Put(prFixedLinkKind, id, rec); e != nil {
			return nil, e
		}
		if e = w.Service.audit(tx, a, "pr_inspection.fixed_link", id, "Owner confirmed a read-only fixed candidate relationship; no execution authorized"); e != nil {
			return nil, e
		}
		return rec, nil
	})
}
