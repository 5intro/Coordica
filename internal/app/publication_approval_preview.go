package app

import (
	"context"
	"errors"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func (s *Service) PreviewTaskPublication(ctx context.Context, a Actor, id string, adapter bool) (domain.PublicationApprovalPreview, error) {
	return s.publicationApproval(ctx, a, id, "", adapter)
}
func (s *Service) PreviewCandidatePublication(ctx context.Context, a Actor, id string, adapter bool) (domain.PublicationApprovalPreview, error) {
	return s.publicationApproval(ctx, a, "", id, adapter)
}
func (s *Service) publicationApproval(ctx context.Context, a Actor, taskID, candidateID string, adapter bool) (domain.PublicationApprovalPreview, error) {
	out := domain.PublicationApprovalPreview{CenterAdapterAvailable: adapter, Issues: []string{}}
	if err := owner(a); err != nil {
		return out, err
	}
	err := s.DB.View(ctx, func(tx *store.Tx) error {
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		out.ProjectVersion, out.CurrentPolicy = p.Version, canonicalPublication(p)
		var t domain.Task
		var c domain.Candidate
		effective := p
		if candidateID != "" {
			if err = tx.Get("candidate", candidateID, &c); err != nil {
				return err
			}
			taskID = c.TaskID
			out.CandidateID, out.CandidateVersion, out.CandidateCommit = c.ID, c.Version, c.Commit
			effective, err = effectiveCandidatePublication(tx, p, c)
			if err != nil {
				return err
			}
			held, err := candidatePublicationHeld(tx, p, c)
			if err != nil {
				return err
			}
			recorded, err := candidatePublicationMigrationRecorded(tx, c.ID)
			if err != nil {
				return err
			}
			out.PublicationBlocked = held || c.State == "review_only"
			out.RequiresPublicationApproval = recorded || out.PublicationBlocked
			if c.State == "review_only" {
				effective.Publication = &domain.PublicationPolicy{Mode: "review_only"}
			}
			if out.PublicationBlocked {
				out.Issues = append(out.Issues, "该候选仅审查或已发生交付迁移；旧特别批准不能作为新发布授权")
			}
			if c.SourceRunID != "" {
				var run domain.Run
				if err = tx.Get("run", c.SourceRunID, &run); err == nil {
					out.SourceNodeID = run.NodeID
				} else if !errors.Is(err, domain.ErrNotFound) {
					return err
				}
			}
		}
		if err = tx.Get("task", taskID, &t); err != nil {
			return err
		}
		out.TaskID, out.TaskVersion = t.ID, t.Version
		if candidateID != "" && t.CurrentCandidateID != c.ID {
			out.PublicationBlocked = true
			out.Issues = append(out.Issues, "候选不再是当前固定候选，不能使用历史审批")
		}
		dev, err := developmentNode(tx, t)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		out.DevelopmentNodeID, out.ReviewNodeID, out.MergeNodeID = dev, t.ReviewNodeID, t.MergeNodeID
		out.EffectivePolicy = canonicalPublication(effective)
		list, err := store.List[domain.Node](tx, "node")
		if err != nil {
			return err
		}
		nodes := map[string]domain.Node{}
		for _, node := range list {
			nodes[node.ID] = node
		}
		producer := dev
		if candidateID != "" {
			producer = out.SourceNodeID
			if producer == "" {
				out.PublicationBlocked = true
				out.Issues = append(out.Issues, "原生产主机不可核对")
			}
			if dev != "" && producer != dev {
				out.PublicationBlocked = true
				out.Issues = append(out.Issues, "当前任务定向开发节点与原生产主机不同")
			}
		}
		out.Publisher = publicationPublisher(effective, producer, nodes)
		if t.Verification != nil {
			out.Publisher = "review_only"
		}
		if domain.ReviewOnlyPublication(effective) {
			out.PublicationBlocked = true
			out.Issues = append(out.Issues, "仅审查方式不发布分支、不创建PR、不合并主线")
		}
		issues, err := publicationRoutingIssues(tx, effective, t, dev, nodes)
		if err != nil {
			return err
		}
		if len(issues) != 0 {
			out.PublicationBlocked = true
			out.Issues = append(out.Issues, issues...)
		}
		if domain.GitHubPublication(effective) && !adapter {
			out.PublicationBlocked = true
			out.Issues = append(out.Issues, "缺少中心 GitHub 发布与只读核对适配器")
		}
		if domain.NodePublication(effective) && producer != "" {
			if n, ok := nodes[producer]; !ok || !publicationNodeEligible(effective, n) {
				out.PublicationBlocked = true
				out.Issues = append(out.Issues, "原生产节点缺少所用仓库的交付能力或协议")
			}
		}
		return nil
	})
	return out, err
}
