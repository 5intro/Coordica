package app

import (
	"encoding/json"
	"errors"
	"fmt"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func canonicalPublication(p domain.Project) domain.PublicationPolicy {
	if p.Publication == nil {
		return domain.PublicationPolicy{Mode: "git", DeliveryMode: "center", RequiredChecks: []string{}}
	}
	v := *p.Publication
	if v.Mode == "" {
		v.Mode = "git"
	}
	if v.DeliveryMode == "" {
		v.DeliveryMode = "center"
	}
	if v.RequiredChecks == nil {
		v.RequiredChecks = []string{}
	}
	return v
}
func publicationPublisher(p domain.Project, nodeID string, nodes map[string]domain.Node) string {
	switch {
	case domain.ReviewOnlyPublication(p):
		return "review_only"
	case !domain.GitHubPublication(p):
		return "center_git"
	case domain.NodeFinalMerge(p):
		return "node_pr_and_merge"
	case domain.NodeCenterFinalMerge(p):
		if nodeID == "" {
			return "unknown"
		}
		if n, ok := nodes[nodeID]; ok && n.LocalCenter {
			return "center_pr"
		}
		return "node_pr_center_merge"
	default:
		return "center_pr"
	}
}
func publicationNodeEligible(p domain.Project, n domain.Node) bool {
	return !n.Revoked && !(n.LocalCenter && domain.NodeFinalMerge(p)) && nodeDeliveryEligible(p, n)
}
func publicationRoutingIssues(tx *store.Tx, p domain.Project, t domain.Task, dev string, nodes map[string]domain.Node) ([]string, error) {
	issues := []string{}
	if t.Verification != nil {
		return issues, nil
	}
	if err := validTaskRouting(tx, p, t); err != nil {
		var problem *domain.Error
		if !errors.As(err, &problem) {
			return nil, err
		}
		issues = append(issues, problem.Message)
	}
	if domain.NodePublication(p) {
		if !taskDirected(t) || dev == "" {
			issues = append(issues, "节点交付要求明确确认原开发主机与份额")
		} else if n, ok := nodes[dev]; !ok {
			issues = append(issues, "原开发节点不存在，保留原任务")
		} else if !publicationNodeEligible(p, n) {
			if n.LocalCenter && domain.NodeFinalMerge(p) {
				issues = append(issues, "旧节点自主合并模式不支持内置执行节点")
			} else {
				issues = append(issues, "原开发节点缺少仓库交付能力、协议或已撤权")
			}
		}
	}
	return issues, nil
}

func publicationTransitionPreview(tx *store.Tx, in domain.PublicationTransitionRequest, adapter bool) (domain.PublicationTransitionPreview, error) {
	out := domain.PublicationTransitionPreview{
		CenterAdapterAvailable: adapter, Blockers: []domain.PublicationTransitionBlocker{}, Tasks: []domain.PublicationTaskImpact{},
		Candidates: []domain.PublicationCandidateImpact{}, Nodes: []domain.PublicationNodeImpact{},
	}
	p, err := getProject(tx)
	if err != nil {
		return out, err
	}
	if err = version(p.Version, in.ExpectedVersion); err != nil {
		return out, err
	}
	if err = explicitPublicationPolicy(p, in.Policy); err != nil {
		return out, err
	}
	next := p
	next.Publication = &in.Policy
	out.ProjectVersion, out.CurrentPolicy, out.RequestedPolicy = p.Version, canonicalPublication(p), canonicalPublication(next)
	block := func(kind, id, reason string) {
		out.Blockers = append(out.Blockers, domain.PublicationTransitionBlocker{Kind: kind, ID: id, Reason: reason})
	}
	if !p.Paused {
		block("project", p.ID, "请先暂停项目；规划和执行继续保持原状态直到停止确认")
	}
	if domain.GitHubPublication(next) && !adapter {
		block("project", p.ID, "中心未配置 GitHub 发布与只读核对适配器")
	}
	if err = publicationTransitionExecutionBlocks(tx, block); err != nil {
		return out, err
	}
	nodes, err := store.List[domain.Node](tx, "node")
	if err != nil {
		return out, err
	}
	nodeMap := map[string]domain.Node{}
	for _, n := range nodes {
		nodeMap[n.ID] = n
		imp := domain.PublicationNodeImpact{NodeID: n.ID, NodeName: n.Name, LocalCenter: n.LocalCenter, CurrentlyEligible: publicationNodeEligible(p, n), RequestedEligible: publicationNodeEligible(next, n), Issues: []string{}}
		if n.LocalCenter && domain.NodeFinalMerge(next) {
			imp.Issues = append(imp.Issues, "旧节点自主合并方式不支持内置节点；确认后不能再领取该方式的开发任务")
		}
		if imp.CurrentlyEligible && !imp.RequestedEligible {
			imp.Issues = append(imp.Issues, "切换将失去交付方式所需的领取资格；必须由 Owner 核对")
		}
		if n.Revoked {
			imp.Issues = append(imp.Issues, "原配对已撤销")
		}
		if domain.NodePublication(next) && !imp.RequestedEligible && !n.Revoked {
			imp.Issues = append(imp.Issues, "未核实本仓库交付能力或所选协议")
		}
		out.Nodes = append(out.Nodes, imp)
	}
	tasks, err := store.List[domain.Task](tx, "task")
	if err != nil {
		return out, err
	}
	candidates, err := store.List[domain.Candidate](tx, "candidate")
	if err != nil {
		return out, err
	}
	frozen := map[string]bool{}
	for _, c := range candidates {
		if c.State == "landed" || c.State == "rejected" || c.State == "invalidated" {
			continue
		}
		gateErr := publicationTransitionCandidateGate(tx, p, next, c)
		if gateErr != nil {
			if !publicationExpectedBlock(gateErr) {
				return out, gateErr
			}
			block("candidate", c.ID, gateErr.Error())
		} else {
			frozen[c.TaskID] = true
		}
		// Resolve candidate publisher from the exact original implementation,
		// not merely from current work share assignment.
		sourceNode := ""
		if c.SourceRunID != "" {
			var run domain.Run
			if err := tx.Get("run", c.SourceRunID, &run); err == nil {
				sourceNode = run.NodeID
			} else if !errors.Is(err, domain.ErrNotFound) {
				return out, err
			}
		}
		effective, err := effectiveCandidatePublication(tx, p, c)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return out, err
		}
		if err != nil {
			effective = p
		}
		if c.State == "review_only" {
			effective.Publication = &domain.PublicationPolicy{Mode: "review_only"}
		}
		imp := domain.PublicationCandidateImpact{CandidateID: c.ID, CandidateVersion: c.Version, TaskID: c.TaskID, State: c.State, Commit: c.Commit, ApprovedCommit: c.ApprovedCommit,
			CurrentPublisher: publicationPublisher(effective, sourceNode, nodeMap), RequestedPublisher: publicationPublisher(next, sourceNode, nodeMap), Issues: []string{}}
		if c.State == "review_only" || gateErr == nil {
			imp.RequestedPublisher = "review_only"
			imp.Issues = append(imp.Issues, "保留固定材料与检查记录；切换不会继承旧审批或解除仅审查冻结")
		}
		if gateErr != nil {
			imp.Issues = append(imp.Issues, gateErr.Error())
		}
		if sourceNode == "" {
			imp.Issues = append(imp.Issues, "原生产主机尚无法核对")
		}
		out.Candidates = append(out.Candidates, imp)
	}
	for _, t := range tasks {
		if domain.TaskFinished(t) {
			continue
		}
		dev, err := developmentNode(tx, t)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return out, err
		}
		imp := domain.PublicationTaskImpact{TaskID: t.ID, TaskVersion: t.Version, TaskTitle: t.Title, State: t.State, DevelopmentNodeID: dev, ReviewNodeID: t.ReviewNodeID, MergeNodeID: t.MergeNodeID,
			CurrentPublisher: publicationPublisher(p, dev, nodeMap), RequestedPublisher: publicationPublisher(next, dev, nodeMap), Issues: []string{}}
		if t.Verification != nil {
			imp.CurrentPublisher, imp.RequestedPublisher = "review_only", "review_only"
		}
		issues, err := publicationRoutingIssues(tx, next, t, dev, nodeMap)
		if err != nil {
			return out, err
		}
		imp.Issues = append(imp.Issues, issues...)
		if frozen[t.ID] {
			imp.RequestedPublisher = "review_only"
			imp.Issues = append(imp.Issues, "当前候选将保持冻结；不能因全局交付设置变更而释放")
		} else {
			for _, reason := range issues {
				block("task", t.ID, reason)
			}
		}
		out.Tasks = append(out.Tasks, imp)
	}
	// Pending PR writes may remain even after an older candidate became
	// rejected/invalidated. Their observed identities must be reconciled.
	if err = publicationTransitionRemoteBlocks(tx, block); err != nil {
		return out, err
	}
	out.Allowed = len(out.Blockers) == 0
	// Include unnormalized actual request and exact visible payload; nil and
	// absent legacy policy can display identically without weakening digest.
	raw, err := json.Marshal(struct {
		View                             domain.PublicationTransitionPreview
		Request                          domain.PublicationTransitionRequest
		PolicyVersion, TestPolicyVersion int64
	}{out, in, p.PolicyVersion, p.TestPolicyVersion})
	if err != nil {
		return out, err
	}
	out.Digest = Hash(string(raw))
	return out, nil
}
func publicationExpectedBlock(err error) bool {
	var problem *domain.Error
	return errors.As(err, &problem) || errors.Is(err, domain.ErrNotFound)
}

func publicationTransitionExecutionBlocks(tx *store.Tx, block func(string, string, string)) error {
	runs, err := store.List[domain.Run](tx, "run")
	if err != nil {
		return err
	}
	for _, r := range runs {
		if active(r) || !r.Quiescent && r.State == "lost" {
			block("run", r.ID, "运行尚未停止或存在未知存活进程")
		}
	}
	planning, err := store.List[domain.PlanningRun](tx, "planning_run")
	if err != nil {
		return err
	}
	for _, r := range planning {
		if r.State == "unknown_live" && !r.TreeStopped || !r.Settled && (r.State == "queued" || r.State == "running" || r.State == "unknown_live" || r.State == "pending_result" || r.State == "cancel_requested") {
			block("planning_run", r.ID, "Leader 请求尚未停止结算")
		}
	}
	intents, err := store.List[domain.Intent](tx, "intent")
	if err != nil {
		return err
	}
	for _, in := range intents {
		if in.State == "prepared" || in.State == "unknown" || in.State == "dispatching" || in.State == "needs_attention" {
			block("intent", in.ID, "原 Git 发布或合并操作尚未核对")
		}
	}
	return nil
}

func publicationTransitionRemoteBlocks(tx *store.Tx, block func(string, string, string)) error {
	revocations, err := store.List[pullReviewRevocation](tx, "pull_review_revocation")
	if err != nil {
		return err
	}
	for _, r := range revocations {
		block("review_revocation", r.CandidateID, "原托管审查状态需要撤销并确认")
	}
	pulls, err := store.List[pullRequestBinding](tx, "pull_request")
	if err != nil {
		return err
	}
	for _, b := range pulls {
		if b.Head != b.Desired || b.DesiredReview != "" && b.ReviewState != b.DesiredReview {
			block("candidate", b.CandidateID, "原分支/PR 或评审状态写入结果尚未核对")
		}
		if b.ReviewState == "success" || b.DesiredReview == "success" {
			var c domain.Candidate
			err := tx.Get("candidate", b.CandidateID, &c)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return err
			}
			if err != nil || c.State != "landed" {
				block("candidate", b.CandidateID, "原托管审查成功状态尚未撤销")
			}
		}
	}
	bindings, err := store.List[nodeDeliveryBinding](tx, "node_delivery")
	if err != nil {
		return err
	}
	for _, b := range bindings {
		if b.Phase != "merged" {
			block("node_delivery", b.Grant.CandidateID, fmt.Sprintf("原节点交付尚未核对（%s）", b.Phase))
			continue
		}
		var c domain.Candidate
		err := tx.Get("candidate", b.Grant.CandidateID, &c)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if err != nil || c.State != "landed" {
			block("node_delivery", b.Grant.CandidateID, "节点合并尚未经中心核对")
		}
	}
	return nil
}
