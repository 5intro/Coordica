package app

import (
	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
	"errors"
	"sort"
	"time"
)

// The protocol facts are scalar, non-authoritative telemetry. In particular
// these are never a substitute for the independent Windows claim digest.
type dispatchProtocol struct {
	Assignment, Progress, Review, Scope, Fixed, Delivery, Intent int
}

func recordDispatchProtocol(tx *store.Tx, node string, req domain.ClaimRequest) error {
	return tx.Put("node_dispatch_protocol", node, dispatchProtocol{req.AssignmentContextVersion, req.ProgressVersion, req.ReviewContractVersion, req.ScopeContinuationVersion, req.FixedHandoffVersion, req.DeliveryOutcomeVersion, req.ExecutionIntentVersion})
}

func dispatchRequest(tx *store.Tx, n domain.Node) (domain.ClaimRequest, bool, error) {
	var p dispatchProtocol
	req := domain.ClaimRequest{Capabilities: n.Capabilities, ExecutionPreflightVersion: n.ExecutionPreflightVersion, ExecutionPreflights: n.ExecutionPreflights, NodeDeliveryRepository: n.NodeDeliveryRepository, NodeCenterMergeVersion: n.NodeCenterMergeVersion, FixedHandoffVersion: n.FixedHandoffVersion}
	if err := tx.Get("node_dispatch_protocol", n.ID, &p); errors.Is(err, domain.ErrNotFound) {
		return req, false, nil
	} else if err != nil {
		return req, false, err
	}
	req.AssignmentContextVersion, req.ProgressVersion, req.ReviewContractVersion = p.Assignment, p.Progress, p.Review
	req.ScopeContinuationVersion, req.FixedHandoffVersion, req.DeliveryOutcomeVersion, req.ExecutionIntentVersion = p.Scope, p.Fixed, p.Delivery, p.Intent
	return req, true, nil
}

func dispatchAssessment(node, kind, code string) domain.DispatchAssessment {
	v := domain.DispatchAssessment{NodeID: node, Kind: kind, Code: code}
	switch code {
	case "eligible":
		v.Reason, v.NextStep = "当前领取门禁预检通过", "Runner 自动轮询；实际领取事务重新核对授权、输入、预算与实时仓库状态。"
	case "no_work":
		v.Reason, v.NextStep = "没有本节点可领取的待办", "等待已批准且符合主责和能力的任务；其他节点的未领取任务不在本机公开范围内。"
	case "other_node":
		v.Reason, v.NextStep = "不属于当前节点职责或独立审查资格", "由原节点领取；Owner 可在授权允许时核对主责绑定。"
	case "unbound":
		v.Reason, v.NextStep = "工作份额或定向节点未确认", "Owner 在任务池的工作份额中确认原节点。"
	case "project_paused":
		v.Reason, v.NextStep = "项目已暂停", "等待 Owner 明确恢复；不会自动取消暂停。"
	case "node_disabled":
		v.Reason, v.NextStep = "节点暂停接收新工作", "在 Agent 管理核对排空、禁用或撤销状态。"
	case "offline":
		v.Reason, v.NextStep = "节点未有新鲜在线证据", "等待原配对重新连接。"
	case "protocol_pending":
		v.Reason, v.NextStep = "缺少当前领取协议或独立在线证据", "等待节点上报；仅版本探测不能证明可领取。"
	case "node_busy":
		v.Reason, v.NextStep = "节点容量已占用或原执行停止未确认", "等原执行或保留资源结算；不要重复派发。"
	case "consultation_pending":
		v.Reason, v.NextStep = "异常咨询执行停止未确认", "核对 Leader 活动中的原执行与停止记录。"
	case "awaiting_approval":
		v.Reason, v.NextStep = "任务契约尚未批准", "合法 Leader 提案可按现有自动审批策略处理；其他草稿须正式批准。"
	case "active_run":
		v.Reason, v.NextStep = "任务已有当前执行", "查看原执行；不重复领取。"
	case "finished":
		v.Reason, v.NextStep = "任务已结束", "保留历史记录；无需重复领取。"
	case "verification":
		v.Reason, v.NextStep = "此任务由程序验证器处理", "在测试中心查看验证，不交给开发 Runner。"
	case "delivery_held":
		v.Reason, v.NextStep = "原交付部分完成、受阻或证据待核验", "在任务详情核对原固定交付及接续条件，不能从主干重做。"
	case "human_decision":
		v.Reason, v.NextStep = "任务当前等待明确的人工决定", "查看阻断池和有效授权；不得自动扩大范围或额度。"
	case "task_hold":
		v.Reason, v.NextStep = "任务当前存在保留或等待状态", "查看任务详情原始原因，满足现有恢复门禁后继续。"
	case "integration_pending":
		v.Reason, v.NextStep = "任务等待候选准备、验证、审查或发布", "查看审查池或原交付记录；不重复启动开发。"
	case "environment":
		v.Reason, v.NextStep = "所需角色工具、模型或隔离预检未通过", "原节点在 Agent 管理核对开发/审查预检及模型授权。"
	case "node_delivery":
		v.Reason, v.NextStep = "交付策略需要原节点支持和确认绑定", "Owner 核对发布策略、任务定向及节点实际能力。"
	case "authorization":
		v.Reason, v.NextStep = "目标、需求、基线或当前授权不满足", "Owner 核对现有目标、授权、需求及初始化基线；不得自动扩大。"
	case "dependency_pending":
		v.Reason, v.NextStep = "前置任务尚未完成", "先完成前置任务；不自动越过依赖。"
	case "resource_pending":
		v.Reason, v.NextStep = "共享资源当前被占用", "等待原任务释放资源和执行结算。"
	case "budget":
		v.Reason, v.NextStep = "当前执行预算不足", "Owner 核对已消耗、剩余及允许额度。"
	case "fixed_input":
		v.Reason, v.NextStep = "固定输入、审查材料或原授权证据不满足", "在原任务详情核对固定提交和来源回执。"
	case "repository_unavailable":
		v.Reason, v.NextStep = "仓库当前读取失败或等待重试", "在设置核对仓库网络及原错误；不可用过时主干替代。"
	default:
		v.Reason, v.NextStep = "当前状态需核对", "查看原任务和执行记录。"
	}
	return v
}

func nodeSlotCount(tx *store.Tx, n domain.Node, runs []domain.Run) (int, error) {
	count := 0
	for _, r := range runs {
		if r.NodeID == n.ID && (active(r) || r.State == "lost" && !r.Quiescent) {
			count++
		}
	}
	held, err := hasDSHReservation(tx, dshFollowupSlot, n.ID)
	if held {
		count++
	}
	return count, err
}

func claimReviewTool(n domain.Node, taskTool string, req domain.ClaimRequest, settings domain.AutomationSettings) string {
	// Retain the exact cross-harness preference from the actual claim.
	for _, separate := range []bool{true, false} {
		for _, capability := range req.Capabilities {
			_, _, valid := taskExecution(n, capability.Tool, settings)
			if (capability.Tool != taskTool) == separate && valid && nodeAllows(n, capability.Tool, "review") && capability.Review && available(req.Capabilities, capability.Tool) && executionPreflightReady(n, capability.Tool, "review") {
				return capability.Tool
			}
		}
	}
	return ""
}

// Shared read-only gates used by the authoritative claim and projection. The
// caller still owns fixed-input fences, contextual material and side effects.
type claimGateResult struct {
	Model, Effort string
	Grant         int64
	Progress      bool
	Code          string
}

func assessClaimGate(tx *store.Tx, n domain.Node, t domain.Task, req domain.ClaimRequest, kind, tool string, settings domain.AutomationSettings) (claimGateResult, error) {
	out := claimGateResult{}
	if err := goalGate(tx, &t, false); err != nil {
		out.Code = "authorization"
		var problem *domain.Error
		if errors.As(err, &problem) && problem.Code == "budget" {
			out.Code = "budget"
		}
		return out, nil
	}
	if !nodeAllows(n, tool, kind) || !available(req.Capabilities, tool) || !executionPreflightReady(n, tool, kind) {
		out.Code = "environment"
		return out, nil
	}
	if kind == "implement" && t.GoalVersion != 0 && tool != "codex" && req.ExecutionIntentVersion != domain.ExecutionIntentVersion {
		out.Code = "protocol_pending"
		return out, nil
	}
	var valid bool
	out.Model, out.Effort, valid = taskExecution(n, tool, settings)
	if !valid {
		out.Code = "environment"
		return out, nil
	}
	ready, err := taskResourcesAvailable(tx, t)
	if err != nil {
		return out, err
	}
	if !ready {
		out.Code = "resource_pending"
		for _, id := range t.Dependencies {
			var dep domain.Task
			if err = tx.Get("task", id, &dep); err != nil {
				return out, err
			}
			if dep.State != "integrated" && dep.State != "verified" {
				out.Code = "dependency_pending"
				break
			}
		}
		return out, nil
	}
	out.Grant, out.Progress, err = executionGrant(tx, t, kind)
	if err != nil {
		return out, err
	}
	if out.Progress && req.ProgressVersion != domain.ProgressVersion {
		out.Code = "protocol_pending"
	} else if !out.Progress && out.Grant <= 0 {
		out.Code = "budget"
		out.Grant = -1
	}
	return out, nil
}

func assessDispatchTask(tx *store.Tx, s *Service, p domain.Project, settings domain.AutomationSettings, n domain.Node, req domain.ClaimRequest, known, bound bool, runs []domain.Run, t domain.Task, nodeCode string) (domain.DispatchAssessment, error) {
	kind := "implement"
	if t.State == "awaiting_integration" {
		kind = "review"
	}
	status := func(c string) (domain.DispatchAssessment, error) { return dispatchAssessment(n.ID, kind, c), nil }
	if domain.TaskFinished(t) {
		return status("finished")
	}
	if t.State == "draft" || t.ApprovedVersion == 0 {
		return status("awaiting_approval")
	}
	if t.CurrentRunID != "" {
		return status("active_run")
	}
	if t.Verification != nil {
		return status("verification")
	}
	if t.State != "ready" && t.State != "awaiting_integration" {
		return status("integration_pending")
	}
	// Routing is checked before node-local environmental readiness to avoid
	// exposing private work from other nodes as this machine's blocked work.
	ok, err := shareClaimEligible(tx, t, n)
	if err != nil {
		return status("fixed_input")
	}
	if !ok || !codexPilotClaimEligible(s.CodexPilotRouting, t, n.ID) {
		if kind == "implement" && t.WorkShareID != "" {
			var sh domain.WorkShare
			if tx.Get("work_share", t.WorkShareID, &sh) == nil && (!sh.Confirmed || sh.NodeID == "") {
				return status("unbound")
			}
		}
		return status("other_node")
	}
	if deliveryHolding(t) {
		o := t.DeliveryOutcome
		if !o.ResumeAuthorized || o.ContinuationState != "ready" {
			return status("delivery_held")
		}
		if o.OriginalNodeID != n.ID {
			return status("other_node")
		}
	}
	if nodeCode != "" {
		return status(nodeCode)
	}
	if t.HoldReason != "" {
		if !bound || !automaticPreclaimRecovery(settings, t, n, runs) {
			switch t.HoldReason {
			case "human_decision", "scope":
				return status("human_decision")
			case "execution_preflight_failed":
				return status("environment")
			case "budget":
				return status("budget")
			default:
				return status("task_hold")
			}
		}
		t.HoldReason = ""
	}
	if !known || !assignmentContextCompatible(req, t) {
		return status("protocol_pending")
	}
	tool := t.Tool
	var candidate *domain.Candidate
	if kind == "review" {
		var c domain.Candidate
		if t.CurrentCandidateID == "" || tx.Get("candidate", t.CurrentCandidateID, &c) != nil {
			return status("fixed_input")
		}
		if c.State != "reviewing" || c.Review != nil {
			return status("integration_pending")
		}
		if !candidateAuthority(tx, t, p, c) {
			return status("authorization")
		}
		if c.ReviewRules != nil && req.ReviewContractVersion != domain.ReviewContractVersion {
			return status("protocol_pending")
		}
		effective, err := effectiveCandidatePublication(tx, p, c)
		if err != nil {
			return status("fixed_input")
		}
		if domain.GitHubPublication(effective) && (c.PullRequest == nil || c.PullRequest.State != "open" || c.PullRequest.Head != c.Commit || c.PullRequest.Base != c.Main || c.PullRequest.SyncError != "") {
			return status("integration_pending")
		}
		if _, err = gitops.ParseOID(c.Commit); err != nil {
			return status("fixed_input")
		}
		candidate = &c
		tool = claimReviewTool(n, t.Tool, req, settings)
		if tool == "" {
			return status("environment")
		}
	} else if !nodeDeliveryEligible(p, n) || domain.NodePublication(p) && !taskDirected(t) {
		return status("node_delivery")
	} else if deliveryHolding(t) {
		// The live main is intentionally unavailable to a read projection.
		// Test the exact authorized frozen value; the actual claim reads main.
		o := t.DeliveryOutcome
		eligible, err := claimDeliveryContinuation(tx, p, t, n, req, o.ResumeMain, s.Now())
		if err != nil {
			return domain.DispatchAssessment{}, err
		}
		if !eligible {
			return status("delivery_held")
		}
	} else if t.ScopeContinuation != nil {
		if req.ScopeContinuationVersion != 1 {
			return status("protocol_pending")
		}
		var old domain.Run
		if tx.Get("run", t.ScopeContinuation.OriginalRunID, &old) != nil {
			return status("fixed_input")
		}
		if old.CandidateID != "" {
			candidate, err = scopeRepairCandidate(tx, t, p, old)
			if err != nil {
				return status("fixed_input")
			}
		}
		if err = validateContinuationClaim(tx, t, p, n, t.ScopeContinuation.Base); err != nil {
			return status("fixed_input")
		}
	} else if t.Repairs > 0 {
		candidate, err = implementationRepairCandidate(tx, t, p)
		if err != nil {
			return status("fixed_input")
		}
		if candidate != nil {
			var handoff fixedHandoffInput
			if err = tx.Get("task_fixed_handoff_input", t.ID, &handoff); err == nil && handoff.Receipt.AuthorizationVersion == t.AuthorizationVersion && handoff.Receipt.CandidateID == candidate.ID {
				if req.FixedHandoffVersion != domain.FixedHandoffVersion || handoff.Receipt.MaterializedDigest == "" {
					return status("fixed_input")
				}
				pending, e := fixedHandoffReviewPending(tx, t.ID)
				if e != nil {
					return domain.DispatchAssessment{}, e
				}
				if pending {
					return status("integration_pending")
				}
			} else if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return domain.DispatchAssessment{}, err
			}
		}
	}
	gate, err := assessClaimGate(tx, n, t, req, kind, tool, settings)
	if err != nil {
		return domain.DispatchAssessment{}, err
	}
	if gate.Code != "" {
		return status(gate.Code)
	}
	contextRun := domain.Run{Kind: kind, PolicyVersion: p.PolicyVersion, BaselineVersion: t.BaselineVersion, BaselineDigest: t.BaselineDigest, RequirementRevisions: copyRequirementBindings(t), GoalVersion: t.GoalVersion, GoalAuthorizationVersion: t.GoalAuthorizationVersion}
	if candidate != nil {
		contextRun.CandidateID = candidate.ID
		if candidate.ReviewRules != nil {
			contextRun.ReviewContractVersion = domain.ReviewContractVersion
			contextRun.ReviewRulesDigest = candidate.ReviewRules.Digest
		}
	}
	if _, err = assignedTaskContext(tx, t, contextRun, p, candidate); err != nil {
		return status("fixed_input")
	}
	if kind == "implement" {
		issue, err := repositoryIssue(tx)
		if err != nil {
			return domain.DispatchAssessment{}, err
		}
		if issue != nil {
			return status("repository_unavailable")
		}
	}
	return status("eligible")
}

func dispatchDiagnostics(tx *store.Tx, s *Service, p domain.Project, settings domain.AutomationSettings, nodes []domain.Node, tasks []domain.Task, runs []domain.Run, runnerVisible map[string]bool, scoped bool) (*domain.DispatchDiagnostics, error) {
	out := &domain.DispatchDiagnostics{Nodes: []domain.NodeDispatchDiagnostics{}, Tasks: map[string][]domain.DispatchAssessment{}}
	blocked, err := unknownConsultation(tx)
	if err != nil {
		return nil, err
	}
	shares, err := store.List[domain.WorkShare](tx, "work_share")
	if err != nil {
		return nil, err
	}
	grants, err := continuousPlanningGrants(tx)
	if err != nil {
		return nil, err
	}
	byShare := map[string]domain.ContinuousPlanningAuthorization{}
	for _, g := range grants {
		byShare[g.WorkShareID] = g
	}
	if !scoped && len(nodes) == 0 {
		for _, t := range tasks {
			if !domain.TaskFinished(t) {
				out.Tasks[t.ID] = []domain.DispatchAssessment{dispatchAssessment("", "implement", "unbound")}
			}
		}
	}
	for _, n := range nodes {
		req, known, err := dispatchRequest(tx, n)
		if err != nil {
			return nil, err
		}
		bound := false
		nodeCode := ""
		busy, err := nodeSlotCount(tx, n, runs)
		if err != nil {
			return nil, err
		}
		switch {
		case p.Paused:
			nodeCode = "project_paused"
		case n.Revoked || n.Draining || n.DisabledNewWork:
			nodeCode = "node_disabled"
		case n.LastSeen.IsZero() || s.Now().Sub(n.LastSeen) < 0 || s.Now().Sub(n.LastSeen) > 30*time.Second:
			nodeCode = "offline"
		case blocked:
			nodeCode = "consultation_pending"
		case busy >= n.Capacity:
			nodeCode = "node_busy"
		}
		if nodeCode == "" && windowsAdmissionNode(n) {
			var presence claimPresence
			err = tx.Get("node_claim_presence", n.ID, &presence)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return nil, err
			}
			if err == nil {
				age := s.Now().Sub(presence.ObservedAt)
				bound = presence.Digest != "" && !presence.ObservedAt.IsZero() && n.LastSeen.Equal(presence.ObservedAt) && age >= 0 && age <= 30*time.Second
				if !bound {
					nodeCode = "protocol_pending"
				}
			} else if req.ExecutionPreflightVersion != 0 {
				nodeCode = "protocol_pending"
			}
			// Do not recreate a claim digest from normalized presentation
			// fields. Its exact request binding remains the actual claim's
			// independent authority, not an output of this projection.
		}
		ns := domain.NodeDispatchDiagnostics{NodeID: n.ID, Reasons: []domain.DispatchReasonCount{}, PlanningStage: []domain.DispatchAssessment{}}
		counts := map[string]int{}
		for _, t := range tasks {
			status, err := assessDispatchTask(tx, s, p, settings, n, req, known, bound, runs, t, nodeCode)
			if err != nil {
				return nil, err
			}
			if !scoped || runnerVisible[t.ID] {
				out.Tasks[t.ID] = append(out.Tasks[t.ID], status)
			}
			switch status.Code {
			case "eligible":
				if status.Kind == "review" {
					ns.Reviewable++
				} else {
					ns.Implementable++
				}
			case "finished", "other_node", "verification": // no private workload counts
			default:
				// The confirmed original-node aggregate may explain why the
				// host is idle before claim, but must contain no task identity
				// or contents. No foreign or unbound work counts in Runner.
				belongs := runnerVisible[t.ID]
				if !belongs && (t.ApprovedVersion > 0 || t.State == "draft") {
					if status.Kind == "review" {
						belongs = t.ReviewNodeID == n.ID
					} else {
						id, e := developmentNode(tx, t)
						if e == nil {
							belongs = id == n.ID
						}
					}
				}
				if belongs || !scoped && (status.Code == "unbound" || t.State == "ready" && !taskDirected(t) && t.CodexPilotNodeID == "") {
					counts[status.Code]++
				}
			}
		}
		if nodeCode != "" {
			ns.ClaimStage = dispatchAssessment(n.ID, "claim", nodeCode)
		} else if ns.Implementable+ns.Reviewable > 0 {
			ns.ClaimStage = dispatchAssessment(n.ID, "claim", "eligible")
		} else {
			ns.ClaimStage = dispatchAssessment(n.ID, "claim", "no_work")
			for _, code := range []string{"delivery_held", "environment", "budget", "authorization", "human_decision", "task_hold", "active_run", "integration_pending", "dependency_pending", "resource_pending", "repository_unavailable", "fixed_input", "protocol_pending", "unbound", "node_delivery", "awaiting_approval"} {
				if counts[code] > 0 {
					ns.ClaimStage = dispatchAssessment(n.ID, "claim", code)
					break
				}
			}
		}
		for code, count := range counts {
			r := dispatchAssessment(n.ID, "claim", code)
			ns.Reasons = append(ns.Reasons, domain.DispatchReasonCount{Code: code, Reason: r.Reason, NextStep: r.NextStep, Count: count})
		}
		sort.Slice(ns.Reasons, func(i, j int) bool { return ns.Reasons[i].Code < ns.Reasons[j].Code })
		ns.ApprovalStage = domain.DispatchAssessment{NodeID: n.ID, Kind: "approval", Code: "manual", Reason: "合法提案仍须正式批准", NextStep: "由 Owner 批准，或开启并明确授权 Leader 自动审批。"}
		if p.Paused {
			ns.ApprovalStage.Code = "project_paused"
			ns.ApprovalStage.Reason = "项目暂停，Leader 不自动审批"
		} else if settings.Enabled && settings.AutoApproveTasks {
			if _, e := approvedContinuousGoal(tx); e != nil {
				ns.ApprovalStage.Code = "no_goal"
				ns.ApprovalStage.Reason = "自动审批已开启，但没有已批准且入场的当前目标"
				ns.ApprovalStage.NextStep = "先确认目标；不能自动批准无目标授权的提案。"
			} else if baselineGate(tx, nil, false) != nil {
				ns.ApprovalStage.Code = "baseline_changed"
				ns.ApprovalStage.Reason = "自动审批已开启，但已批准共享基线不满足"
				ns.ApprovalStage.NextStep = "核对原基线授权。"
			} else {
				ns.ApprovalStage.Code = "enabled"
				ns.ApprovalStage.Reason = "Leader 自动审批已启用（仅针对合法、当前授权的提案）"
				ns.ApprovalStage.NextStep = "不等同于所有草稿已批准，也不会生成新任务。"
			}
		}
		for _, sh := range shares {
			if sh.NodeID != n.ID {
				continue
			}
			g := byShare[sh.ID]
			if g.Version == 0 {
				g.WorkShareID, g.NodeID, g.WorkShareVersion = sh.ID, sh.NodeID, sh.Version
			}
			state, err := continuousPlanningStatus(tx, s, g)
			if err != nil {
				return nil, err
			}
			if scoped {
				// Only finite status categories and safe generic hints for
				// the node's own share, never private requirement IDs.
				ns.PlanningStage = append(ns.PlanningStage, domain.DispatchAssessment{NodeID: n.ID, Kind: "planning", Code: state.Status, Reason: safePlanningReason(state.Status), NextStep: "请 Owner 在持续规划授权页面核对本机份额；不自动变更原授权。"})
			} else {
				ns.PlanningStage = append(ns.PlanningStage, domain.DispatchAssessment{NodeID: n.ID, Kind: "planning", Code: state.Status, Reason: state.Reason, NextStep: state.NextStep})
			}
		}
		if len(ns.PlanningStage) == 0 {
			reason := "本机没有已绑定工作份额"
			code := "unbound"
			if _, e := approvedContinuousGoal(tx); e != nil {
				code = "no_goal"
				reason = "没有已批准且已入场的目标"
			}
			ns.PlanningStage = append(ns.PlanningStage, domain.DispatchAssessment{NodeID: n.ID, Kind: "planning", Code: code, Reason: reason, NextStep: "由 Owner 确认目标和本机工作份额后再授予持续规划范围。"})
		}
		out.Nodes = append(out.Nodes, ns)
	}
	return out, nil
}

func safePlanningReason(code string) string {
	switch code {
	case "no_goal":
		return "没有已批准且已入场的目标"
	case "unbound":
		return "本机份额未确认"
	case "unauthorized", "revoked":
		return "持续规划授权未确认或已撤销"
	case "paused":
		return "项目暂停或规划自动化未启用"
	case "dependencies", "acceptance_pending", "stop_evidence":
		return "前置阶段验收或停止证据不足"
	case "offline":
		return "原主机离线"
	case "environment":
		return "原主机执行环境不满足"
	case "ready":
		return "本机份额持续规划条件待触发"
	case "fulfilled", "complete", "completed", "no_remaining":
		return "授权范围内无剩余需求"
	case "budget":
		return "规划额度不足"
	case "already_covered":
		return "已授权需求均已有任务或历史签收；待核对现有工作"
	default:
		return "持续规划仍等待当前授权或原任务结束"
	}
}
