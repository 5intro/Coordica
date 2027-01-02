package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

const continuousPlanningPurpose = "continuous_planning"

// Stable keys are consumed by the durable planning_run itself. A model error,
// empty response, cancellation or restart never creates a second run for the
// same authorized requirement. A new Owner grant is the only renewal.
func continuousPlanningRunID(share string, version int64, requirement string) string {
	return "plan_cont_" + Hash(fmt.Sprintf("%s\x00%d\x00%s", share, version, requirement))[:32]
}
func continuousPlanningProposalKey(r domain.PlanningRun) string {
	return "continuous_" + strings.TrimPrefix(r.ID, "plan_cont_")
}
func continuousPlanningStatus(tx *store.Tx, s *Service, g domain.ContinuousPlanningAuthorization) (domain.ContinuousPlanningStatus, error) {
	return assessContinuousPlanning(tx, s, g, "", true)
}

// A running/queued assessment may not count its own planning record as a
// competing event. Its reserved planning time is checked during admission,
// not again after reservation filled the remaining allowance.
func assessContinuousPlanning(tx *store.Tx, s *Service, g domain.ContinuousPlanningAuthorization, ownRun string, checkBudget bool) (domain.ContinuousPlanningStatus, error) {
	v := domain.ContinuousPlanningStatus{WorkShareID: g.WorkShareID, AuthorizationVersion: g.Version, NodeID: g.NodeID, RemainingRequirementIDs: []string{}}
	status := func(code, reason, next string) (domain.ContinuousPlanningStatus, error) {
		v.Status, v.Reason, v.NextStep = code, reason, next
		return v, nil
	}
	d, err := goalDocument(tx)
	if err != nil {
		return v, err
	}
	if d.Version == 0 || d.Status != "admitted" || d.ApprovedVersion != d.Version || d.ApprovedAuthorizationVersion != d.AuthorizationVersion || d.AdmittedDocumentVersion != d.Version || d.AdmittedAuthorizationVersion != d.AuthorizationVersion || len(documentMissing(d)) != 0 {
		return status("no_goal", "没有已批准且已结构化入场的目标", "完成目标确认与规划入场。")
	}
	var sh domain.WorkShare
	if err = tx.Get("work_share", g.WorkShareID, &sh); errors.Is(err, domain.ErrNotFound) {
		return status("unbound", "工作份额不存在", "核对工作份额。")
	} else if err != nil {
		return v, err
	}
	if !sh.Confirmed || sh.NodeID == "" {
		return status("unbound", "预留份额尚未绑定已确认主机", "Owner 确认原节点绑定。")
	}
	v.NodeID = sh.NodeID
	if g.Version == 0 {
		return status("unauthorized", "尚无持续规划授权", "Owner 选择明确剩余需求、路径和前置任务。")
	}
	if !g.Enabled {
		return status("revoked", "持续规划授权已撤销", "保留既有任务；如需再规划由 Owner 明确授权新版本。")
	}
	if err = continuousPlanningAuthorizationCurrent(tx, g); err != nil {
		var problem *domain.Error
		if !errors.As(err, &problem) {
			return v, err
		}
		return status(problem.Code, "授权已失效："+problem.Message, "核对当前目标、基线、份额、需求和前置任务，重新明确授权。")
	}
	p, err := getProject(tx)
	if err != nil {
		return v, err
	}
	settings, err := automation(tx)
	if err != nil {
		return v, err
	}
	if p.Paused || !settings.Enabled {
		return status("paused", "项目暂停或规划自动化未启用", "保持暂停或由 Owner 恢复原设置。")
	}
	if baselineGate(tx, nil, false) != nil {
		return status("baseline_changed", "已批准共享基线不可用", "先核对原基线；禁止扩大权限。")
	}
	if pending, err := pendingGoalRequirementChange(tx, d); err != nil {
		return v, err
	} else if pending {
		return status("requirement_change", "目标存在尚未解决的需求变更", "先完成原需求变更评估。")
	}
	var n domain.Node
	if err = tx.Get("node", sh.NodeID, &n); errors.Is(err, domain.ErrNotFound) {
		return status("revoked", "原节点已移除", "Owner 确认新的工作份额授权。")
	} else if err != nil {
		return v, err
	}
	if n.Revoked {
		return status("revoked", "原节点已撤销", "Owner 确认原授权。")
	}
	if n.DisabledNewWork || n.Draining {
		return status("node_disabled", "原节点暂停接收新工作", "等待原节点恢复；不自动改派。")
	}
	if n.LastSeen.IsZero() || s.Now().Sub(n.LastSeen) < 0 || s.Now().Sub(n.LastSeen) > 30*time.Second {
		return status("offline", "原主机离线", "等待原配对重新连接；不自动改派。")
	}
	if _, _, ok := taskExecution(n, settings.DevelopmentTool, settings); !ok || !available(n.Capabilities, settings.DevelopmentTool) || !nodeAllows(n, settings.DevelopmentTool, "implement") || !executionPreflightReady(n, settings.DevelopmentTool, "implement") || !nodeDeliveryEligible(p, n) {
		return status("environment", "原主机工具、模型、交付或执行预检不满足", "在原节点核对诊断；不替换工具或扩大权限。")
	}
	tasks, err := store.List[domain.Task](tx, "task")
	if err != nil {
		return v, err
	}
	byID := map[string]domain.Task{}
	for _, t := range tasks {
		byID[t.ID] = t
	}
	runs, err := store.List[domain.PlanningRun](tx, "planning_run")
	if err != nil {
		return v, err
	}
	// Prior events remain visible even when nothing legal remains. A failed
	// or rejected event cannot be bypassed by silently starting the next.
	for _, r := range runs {
		b := r.ContinuousPlanning
		if r.ID == ownRun || b == nil || b.WorkShareID != g.WorkShareID || b.AuthorizationVersion != g.Version {
			continue
		}
		v.RunID = r.ID
		switch r.State {
		case "queued", "running", "pending_result", "unknown_live", "cancel_requested":
			return status("planning", "同一授权已有持续规划事件", "核对 Leader 活动与停止回执。")
		case "succeeded":
			if len(r.TaskIDs) == 0 {
				return status("event_consumed", "此前规划未产生合法任务", "核对原建议；须 Owner 明确调整授权才能再规划。")
			}
			for _, id := range r.TaskIDs {
				t, ok := byID[id]
				if !ok || t.State == "cancelled" {
					return status("event_consumed", "此前建议不存在或已取消", "保留历史；由 Owner 核对授权。")
				}
				if t.WorkShareID != g.WorkShareID || t.DevelopmentNodeID != g.NodeID || t.GoalVersion != g.GoalVersion || t.GoalAuthorizationVersion != g.GoalAuthorizationVersion || t.BaselineVersion != g.BaselineVersion || t.BaselineDigest != g.BaselineDigest {
					return status("planning_predecessor_changed", "上一阶段的原机、职责或批准范围已变化", "Owner 核对交接和既有授权；不改派下一阶段。")
				}
				if t.State != "integrated" && t.State != "verified" {
					return status(continuousTaskWait(t), "上一阶段仍未完成", "先完成审批、执行、返修或证据核对。")
				}
				if err := requireQuiescence(tx, t.ID); err != nil {
					if !isContinuousDomainError(err) {
						return v, err
					}
					return status("stop_evidence", "上一阶段停止证据不足", "先核对原执行停止回执。")
				}
				if accepted, err := continuousStageAccepted(tx, t); err != nil {
					return v, err
				} else if !accepted {
					return status("acceptance_pending", "上一阶段缺少当前固定提交的完整验收或执行证据", "先核对前一阶段的验收记录。")
				}
			}
		default:
			if _, err := continuousPinnedAcceptancePlan(tx, g, b); err != nil {
				if !isContinuousDomainError(err) {
					return v, err
				}
				return status("event_consumed", err.Error(), "核对正式验收标准及原授权；不自动重试或生成替代任务。")
			}
			return status("event_consumed", "此前规划已失败、取消或过期", "核对 Leader 活动；不自动重试或生成替代任务。")
		}
	}
	// Stop evidence and predecessor completion are independent of green
	// planning or implementation receipts.
	for _, id := range g.PredecessorTaskIDs {
		t, ok := byID[id]
		if !ok || t.ApprovedVersion == 0 || t.State != "integrated" && t.State != "verified" {
			return status("dependencies", "前置任务未达到已集成或已验证状态", "先完成原前置任务，不越过依赖。")
		}
		if err := requireQuiescence(tx, id); err != nil {
			if !isContinuousDomainError(err) {
				return v, err
			}
			return status("stop_evidence", "前置任务停止证据不足", "核对原前置任务运行。")
		}
		if accepted, err := continuousStageAccepted(tx, t); err != nil {
			return v, err
		} else if !accepted {
			return status("acceptance_pending", "前置任务缺少当前固定提交的完整验收或执行证据", "核对固定提交验收记录后继续。")
		}
	}
	covered := map[string]bool{}
	finished := map[string]bool{}
	unfinished := map[string]bool{}
	for _, t := range tasks {
		for _, id := range t.RequirementIDs {
			covered[id] = true
			if !containsPaths(g.RequirementIDs, []string{id}) {
				continue
			}
			if t.ApprovedVersion > 0 && (t.State == "integrated" || t.State == "verified") {
				accepted, err := continuousStageAccepted(tx, t)
				if err != nil {
					return v, err
				}
				if accepted {
					finished[id] = true
				} else {
					unfinished[id] = true
				}
			} else {
				unfinished[id] = true
			}
		}
		if t.WorkShareID != g.WorkShareID {
			// A later ordinary draft or scope revision in another share is
			// not authority to reclaim that work. Recheck dynamically at
			// queue/reserve/watch/apply, even for different requirements.
			if !domain.TaskFinished(t) && (t.WorkShareID != "" || t.GoalVersion == g.GoalVersion && t.GoalAuthorizationVersion == g.GoalAuthorizationVersion) && continuousPathsOverlap(g.AllowedPaths, t.AllowedPaths) {
				return status("scope_conflict", "另一份额或当前目标的未结束任务范围重叠", "先处理原任务或 Owner 明确调整份额范围；禁止抢占。")
			}
			continue
		}
		if err := requireQuiescence(tx, t.ID); err != nil {
			if !isContinuousDomainError(err) {
				return v, err
			}
			return status("stop_evidence", "原份额仍有未确认停止的执行", "核对原候选和执行回执。")
		}
		if !domain.TaskFinished(t) {
			return status(continuousTaskWait(t), "原份额仍有未完成任务", "先处理原任务的审批、返修或证据；禁止重复生单。")
		}
	}
	executions, err := store.List[domain.Run](tx, "run")
	if err != nil {
		return v, err
	}
	for _, r := range executions {
		if r.NodeID == n.ID && !r.Quiescent && (active(r) || r.State == "lost") {
			return status("in_flight", "原节点仍有实际执行", "等待原运行完成及停止结算。")
		}
	}
	signoffs, err := store.List[domain.AcceptanceSignoff](tx, "acceptance_signoff")
	if err != nil {
		return v, err
	}
	for _, sf := range signoffs {
		// A recorded signoff is an existing acceptance point, not free work.
		if sf.State == "accepted" && containsPaths(g.RequirementIDs, []string{sf.RequirementID}) {
			// A standalone signoff lacks the task's goal/baseline binding;
			// preserve it as covered awaiting reconciliation, not proof
			// that this newer grant's responsibilities have completed.
			covered[sf.RequirementID] = true
		}
	}
	for _, id := range g.RequirementIDs {
		if !covered[id] {
			v.RemainingRequirementIDs = append(v.RemainingRequirementIDs, id)
		}
	}
	if len(v.RemainingRequirementIDs) == 0 {
		for _, id := range g.RequirementIDs {
			if !finished[id] || unfinished[id] {
				return status("already_covered", "已授权需求均已被既有任务或历史签收覆盖，但并非全部完成", "先核对已有任务；禁止创建重复替代。")
			}
		}
		return status("completed", "已授权职责已有完成或签收覆盖", "无需继续规划；核对原任务而非创建替代。")
	}
	sort.Strings(v.RemainingRequirementIDs)
	if _, _, err := continuousAcceptancePlan(tx, g, v.RemainingRequirementIDs[0]); err != nil {
		if !isContinuousDomainError(err) {
			return v, err
		}
		return status("acceptance_pending", err.Error(), "Owner 核对正式验收标准后继续；不扩大权限。")
	}
	if checkBudget && planningGrant(settings, d) <= 0 {
		return status("budget", "规划或目标剩余额度不足", "Owner 核对现有预算；不自动加额。")
	}
	return status("ready", "原份额存在明确未覆盖需求，前置和静止检查已满足", "按原节点提出一项任务；已独立授权 Leader 自动批准时走既有批准校验。")
}
func isContinuousDomainError(err error) bool { var d *domain.Error; return errors.As(err, &d) }
func continuousTaskWait(t domain.Task) string {
	switch t.HoldReason {
	case "paused":
		return "paused"
	case "execution_preflight_failed":
		return "environment"
	case "human_decision", "failure_assessment", "budget", "scope_requested", "scope_denied", "check_configuration", "offline", "tests_failed", "delivery_blocked", "delivery_partial", "delivery_verification":
		return "repair_or_evidence"
	}
	if t.CurrentCandidateID != "" || t.State == "awaiting_integration" {
		return "repair_or_evidence"
	}
	if t.State == "draft" {
		return "awaiting_approval"
	}
	return "in_flight"
}

func (w *PlanningWorker) queueContinuousPlanning(ctx context.Context) error {
	s := w.Service
	return s.DB.Update(ctx, func(tx *store.Tx) error {
		plans, err := store.List[domain.PlanningRun](tx, "planning_run")
		if err != nil {
			return err
		}
		for _, r := range plans {
			switch r.State {
			case "queued", "running", "pending_result", "unknown_live", "cancel_requested":
				return nil
			}
		}
		busy, err := initializationBusy(tx)
		if err != nil || busy {
			return err
		}
		grants, err := continuousPlanningGrants(tx)
		if err != nil {
			return err
		}
		sort.Slice(grants, func(i, j int) bool { return grants[i].WorkShareID < grants[j].WorkShareID })
		for _, g := range grants {
			v, err := continuousPlanningStatus(tx, s, g)
			if err != nil {
				return err
			}
			if v.Status != "ready" {
				continue
			}
			requirement := v.RemainingRequirementIDs[0]
			id := continuousPlanningRunID(g.WorkShareID, g.Version, requirement)
			var old domain.PlanningRun
			if err = tx.Get("planning_run", id, &old); err == nil {
				continue
			} else if !errors.Is(err, domain.ErrNotFound) {
				return err
			}
			settings, err := automation(tx)
			if err != nil {
				return err
			}
			deps, versions, err := continuousPredecessorBinding(tx, g, "")
			if err != nil {
				return err
			}
			pin, _, err := continuousAcceptancePlan(tx, g, requirement)
			if err != nil {
				return err
			}
			b := domain.ContinuousPlanningRunBinding{AcceptancePlanPin: &pin, WorkShareID: g.WorkShareID, AuthorizationVersion: g.Version, NodeID: g.NodeID, RequirementID: requirement, PredecessorTaskIDs: deps, PredecessorAuthorizationVersions: versions}
			r := domain.PlanningRun{ID: id, Version: 1, Generation: 1, State: "queued", Purpose: continuousPlanningPurpose, ContinuousPlanning: &b, DocumentVersion: g.GoalVersion, AuthorizationVersion: g.GoalAuthorizationVersion, BaselineVersion: g.BaselineVersion, BaselineDigest: g.BaselineDigest, AutomationVersion: settings.Version, MaxRetries: 0, Leader: leaderChoice(settings), Detail: "持续规划：原份额、原节点、单一未覆盖需求；仅提出任务，按现有 Owner 审批策略处理"}
			if err = tx.Put("planning_run", id, r); err != nil {
				return err
			}
			return s.audit(tx, Actor{ID: "center"}, "planning.continuous_queued", id, g.WorkShareID+" / "+requirement)
		}
		return nil
	})
}

// Read exactly the plan for the already-bound requirement. A registered
// obsolete plan is not the same as no plan; Owner must resolve its revision.
func continuousAcceptancePlan(tx *store.Tx, g domain.ContinuousPlanningAuthorization, id string) (domain.ContinuousPlanningAcceptancePin, *domain.AcceptancePlan, error) {
	pin := domain.ContinuousPlanningAcceptancePin{Revision: g.RequirementRevisions[id]}
	if pin.Revision <= 0 {
		return pin, nil, domain.Fail("continuous_planning_stale", "缺少已授权需求版本")
	}
	var plan domain.AcceptancePlan
	if err := tx.Get("acceptance_plan", id, &plan); errors.Is(err, domain.ErrNotFound) {
		return pin, nil, nil
	} else if err != nil {
		return pin, nil, err
	}
	if plan.RequirementID != id || plan.Revision != pin.Revision || plan.Version <= 0 || domain.ValidateAcceptancePlan(plan) != nil {
		return pin, nil, domain.Fail("continuous_planning_stale", "正式验收计划与当前需求版本不一致")
	}
	encoded, err := json.Marshal(plan)
	if err != nil {
		return pin, nil, err
	}
	pin.Exists, pin.Version, pin.Digest = true, plan.Version, Hash(string(encoded))
	return pin, &plan, nil
}

func continuousPinnedAcceptancePlan(tx *store.Tx, g domain.ContinuousPlanningAuthorization, b *domain.ContinuousPlanningRunBinding) (*domain.AcceptancePlan, error) {
	if b == nil || b.AcceptancePlanPin == nil {
		return nil, domain.Fail("continuous_planning_stale", "旧规划事件未固定正式验收计划；Owner 需核对后重新授权")
	}
	pin, plan, err := continuousAcceptancePlan(tx, g, b.RequirementID)
	if err != nil {
		return nil, err
	}
	if pin != *b.AcceptancePlanPin {
		return nil, domain.Fail("continuous_planning_stale", "正式验收计划已变化；Owner 需核对后重新授权")
	}
	return plan, nil
}

// Re-evaluate the immutable binding before reserve, launch, heartbeat and
// application. The model cannot use a prior grant after pause/revocation,
// loss of original node, dependency regression, or parallel coverage.
func continuousPlanningRunAuthority(tx *store.Tx, s *Service, r domain.PlanningRun, checkBudget bool) (domain.ContinuousPlanningAuthorization, error) {
	var g domain.ContinuousPlanningAuthorization
	if r.Purpose != continuousPlanningPurpose {
		return g, nil
	}
	b := r.ContinuousPlanning
	if b == nil || r.ID != continuousPlanningRunID(b.WorkShareID, b.AuthorizationVersion, b.RequirementID) {
		return g, domain.Fail("continuous_planning_stale", "持续规划绑定不一致")
	}
	if err := tx.Get("continuous_planning_authorization", b.WorkShareID, &g); err != nil {
		return g, err
	}
	settings, err := automation(tx)
	if err != nil {
		return g, err
	}
	if g.Version != b.AuthorizationVersion || g.NodeID != b.NodeID || settings.Version != r.AutomationVersion || r.DocumentVersion != g.GoalVersion || r.AuthorizationVersion != g.GoalAuthorizationVersion || r.BaselineVersion != g.BaselineVersion || r.BaselineDigest != g.BaselineDigest {
		return g, domain.Fail("continuous_planning_stale", "持续规划授权、前置、原机或规划版本已变化")
	}
	if _, err := continuousPinnedAcceptancePlan(tx, g, b); err != nil {
		return g, err
	}
	v, err := assessContinuousPlanning(tx, s, g, r.ID, checkBudget)
	if err != nil {
		return g, err
	}
	if v.Status != "ready" || len(v.RemainingRequirementIDs) == 0 || v.RemainingRequirementIDs[0] != b.RequirementID {
		return g, domain.Fail("continuous_planning_stale", "持续规划不再就绪："+v.Reason)
	}
	deps, versions, err := continuousPredecessorBinding(tx, g, r.ID)
	if err != nil {
		return g, err
	}
	if !sameStrings(deps, b.PredecessorTaskIDs) || !maps.Equal(versions, b.PredecessorAuthorizationVersions) {
		return g, domain.Fail("continuous_planning_stale", "既有阶段依赖或授权版本已变化")
	}
	return g, nil
}
func continuousPlanningCurrent(tx *store.Tx, s *Service, r domain.PlanningRun) bool {
	_, err := continuousPlanningRunAuthority(tx, s, r, false)
	return err == nil
}

// Accept one proposal (or a bounded no-task reply), with no model-granted
// approval, scope modification, work-share creation, or goal mutation.
// Only the separate Owner-delegated approval policy may approve the final
// bound task after all continuous-planning checks succeed.
// Reuse derivePlan's strict existing task, requirement, path, check-input
// and allocation checks, then insert already-satisfied explicit predecessor
// edges and the original node in the same transaction.
func (s *Service) deriveContinuousPlan(tx *store.Tx, r *domain.PlanningRun, d *domain.PlanningDocument, result domain.LeaderResult) error {
	g, err := continuousPlanningRunAuthority(tx, s, *r, false)
	if err != nil {
		return err
	}
	b := r.ContinuousPlanning
	if len(result.TaskApprovals) > 0 || len(result.Scopes) > 0 || len(result.Tasks) > 1 || len(result.MajorDecisions) > 0 {
		return domain.Fail("invalid_plan", "持续规划仅允许一项新草稿或无任务说明，不得审批、扩大范围或改变项目决策")
	}
	if len(result.Tasks) == 0 {
		r.Detail = "Leader 未提出合法剩余任务；本次事件已结束，请核对原建议"
		r.State = "succeeded"
		return nil
	}
	q := result.Tasks[0]
	if !result.Ready || len(result.MissingItems) > 0 || len(result.Clarifications) > 0 || q.Key != continuousPlanningProposalKey(*r) || q.WorkShareID != g.WorkShareID || q.WorkShareTitle != "" || q.ProposedNodeID != "" || q.ParentTaskID != "" || q.TestRunID != "" || len(q.Dependencies) > 0 || len(q.RequirementIDs) != 1 || q.RequirementIDs[0] != b.RequirementID {
		return domain.Fail("invalid_plan", "持续规划草稿必须严格匹配单一授权需求、原份额与固定键；不得自行改派或附加依赖")
	}
	if err = validateTaskScope(tx, q.Paths); err != nil {
		return err
	}
	if !continuousScopeContained(q.Paths, g.AllowedPaths) {
		return domain.Fail("scope", "持续规划草稿超出 Owner 确认的精确路径")
	}
	plans, err := store.List[domain.PlanningRun](tx, "planning_run")
	if err != nil {
		return err
	}
	for _, old := range plans {
		for _, mapping := range old.TaskMapping {
			if mapping.Key == q.Key {
				return domain.Fail("conflict", "持续规划事件已提出任务")
			}
		}
	}
	// derivePlan deliberately leaves continuous proposals unapproved until
	// their final node and historical predecessor edges have been bound.
	p, err := getProject(tx)
	if err != nil {
		return err
	}
	settings, err := automation(tx)
	if err != nil {
		return err
	}
	approvalRun := *r
	auto, err := leaderTaskApprovalEnabled(tx, approvalRun, *d, p, settings, result.Ready)
	if err != nil {
		return err
	}
	if err = s.derivePlan(tx, r, d, result); err != nil {
		return err
	}
	if len(r.TaskIDs) != 1 {
		return domain.Fail("invalid_plan", "持续规划必须产生一项新的独立草稿")
	}
	var t domain.Task
	if err = tx.Get("task", r.TaskIDs[0], &t); err != nil {
		return err
	}
	if t.State != "draft" || t.ApprovedVersion != 0 || t.CurrentRunID != "" || t.WorkShareID != b.WorkShareID {
		return domain.Fail("conflict", "持续规划不能自动批准或派发")
	}
	t.DevelopmentNodeID = b.NodeID
	t.Dependencies = append([]string{}, b.PredecessorTaskIDs...)
	r.Detail = "已提出原份额、原机、原前置依赖的独立草稿；等待既有审批流程"
	if auto {
		approved, err := s.approveLeaderTask(tx, approvalRun, &t, p, false)
		if err != nil {
			return err
		}
		if approved {
			r.Detail = "已按 Owner 授权自动批准原份额、原机、原前置依赖的下一阶段；等待原节点领取"
		}
	}
	if err = tx.Put("task", t.ID, t); err != nil {
		return err
	}
	r.State = "succeeded"
	return nil
}

// A concrete path in a planning grant is one exact file, not a root. A
// terminal directory/** (or directory/) grants only that directory's tree.
func continuousScopeContained(paths, allowed []string) bool {
	if len(paths) == 0 {
		return false
	}
	for _, p := range paths {
		pdir := strings.HasSuffix(p, "/**") || strings.HasSuffix(p, "/")
		pb := strings.TrimSuffix(strings.TrimSuffix(p, "/**"), "/")
		ok := false
		for _, a := range allowed {
			adir := strings.HasSuffix(a, "/**") || strings.HasSuffix(a, "/")
			ab := strings.TrimSuffix(strings.TrimSuffix(a, "/**"), "/")
			if adir && (strings.HasPrefix(pb, ab+"/") || pdir && pb == ab) || !adir && !pdir && p == a {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// Existing dependency completion is sufficient when the project did not
// define a separate acceptance plan. Where a formal acceptance plan exists,
// a green execution or merged commit is not a signoff. Require the current
// signoff attached to the actual fixed candidate/verification commit.
func continuousStageAccepted(tx *store.Tx, t domain.Task) (bool, error) {
	if t.ApprovedVersion == 0 || t.CurrentRunID != "" || t.HoldReason != "" || t.State != "integrated" && t.State != "verified" || len(t.RequirementIDs) == 0 {
		return false, nil
	}
	if err := goalAuthority(tx, &t, false); err != nil {
		if isContinuousDomainError(err) || errors.Is(err, domain.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if err := requireQuiescence(tx, t.ID); err != nil {
		if isContinuousDomainError(err) {
			return false, nil
		}
		return false, err
	}
	p, err := getProject(tx)
	if err != nil {
		return false, err
	}
	commit := ""
	if t.Verification != nil && t.State == "verified" {
		v := t.Verification
		runs, err := store.List[domain.Run](tx, "run")
		if err != nil {
			return false, err
		}
		for _, r := range runs {
			report := r.TestReport
			if r.Kind == "verification" && r.Generation == t.Generation && r.Base == v.Commit && receiptMatchesTask(r, t, p) && finishedReviewEvidence(r) && report != nil && report.Commit == v.Commit && report.Digest == v.Digest && report.SuiteID == v.Suite.ID && report.SuiteVersion == v.Suite.Version && domain.ChecksPassed(v.Suite.Checks, report.Checks) {
				commit = v.Commit
				break
			}
		}
	} else if t.State == "integrated" {
		var c domain.Candidate
		if err = tx.Get("candidate", t.CurrentCandidateID, &c); errors.Is(err, domain.ErrNotFound) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		if c.State != "landed" || c.TaskID != t.ID || c.Commit == "" || c.Review == nil || c.Review.Verdict != "approve" || c.Review.Candidate != c.Commit {
			return false, nil
		}
		evidence, err := fixedReviewEvidenceBounded(tx, t, p, &c, 0, 0)
		if err != nil {
			return false, err
		}
		if evidence == nil || evidence.Source == nil || evidence.Validation == nil || len(evidence.Missing) > 0 {
			return false, nil
		}
		var review domain.Run
		if err = tx.Get("run", c.Review.RunID, &review); errors.Is(err, domain.ErrNotFound) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		if review.Kind != "review" || review.Base != c.Commit || review.CandidateID != c.ID || !receiptMatchesTask(review, t, p) || !finishedReviewEvidence(review) {
			return false, nil
		}
		var archived domain.Review
		if err = tx.Get("review_receipt", review.ID, &archived); errors.Is(err, domain.ErrNotFound) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		if archived.RunID != review.ID || archived.Candidate != c.Commit || archived.Verdict != "approve" {
			return false, nil
		}
		// Existing completed publication intent is the actual integration receipt.
		intents, err := store.List[domain.Intent](tx, "intent")
		if err != nil {
			return false, err
		}
		for _, in := range intents {
			if in.CandidateID == c.ID && in.Desired == c.Commit && in.State == "completed" {
				commit = c.Commit
				break
			}
		}
		if commit != "" && c.PullRequest != nil && c.PullRequest.State == "merged" && c.PullRequest.MergeCommit != "" {
			commit = c.PullRequest.MergeCommit
		}
	}
	if commit == "" {
		return false, nil
	}
	// Where an explicit acceptance plan exists, execution/merge success does
	// not stand in for an exact Owner signoff.
	for _, id := range t.RequirementIDs {
		var plan domain.AcceptancePlan
		err := tx.Get("acceptance_plan", id, &plan)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		sf, err := readSignoff(tx, signoffKey(id, commit))
		if err != nil {
			return false, err
		}
		current, err := continuousSignoffCurrent(tx, sf)
		if err != nil || !current {
			return false, err
		}
	}
	return true, nil
}
func continuousSignoffCurrent(tx *store.Tx, sf domain.AcceptanceSignoff) (bool, error) {
	if sf.State != "accepted" || sf.Commit == "" {
		return false, nil
	}
	cov, err := acceptanceCoverage(tx, sf.RequirementID, sf.Commit)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return signoffReady(cov) && sf.CoverageDigest == cov.Digest && sf.Revision == cov.Plan.Revision && sf.PlanVersion == cov.Plan.Version, nil
}

// Every succeeding stage explicitly depends on Owner-pinned upstream tasks
// and prior completed proposals in this grant. Pin their current authority
// in the new immutable event, rather than using an implicit timeline.
func continuousPredecessorBinding(tx *store.Tx, g domain.ContinuousPlanningAuthorization, ownRun string) ([]string, map[string]int64, error) {
	ids := append([]string{}, g.PredecessorTaskIDs...)
	versions := map[string]int64{}
	for k, v := range g.PredecessorAuthorizationVersions {
		versions[k] = v
	}
	runs, err := store.List[domain.PlanningRun](tx, "planning_run")
	if err != nil {
		return nil, nil, err
	}
	additional := []string{}
	for _, r := range runs {
		b := r.ContinuousPlanning
		if r.ID == ownRun || b == nil || b.WorkShareID != g.WorkShareID || b.AuthorizationVersion != g.Version || r.State != "succeeded" {
			continue
		}
		for _, id := range r.TaskIDs {
			var t domain.Task
			if err = tx.Get("task", id, &t); err != nil {
				return nil, nil, err
			}
			if _, exists := versions[id]; !exists {
				additional = append(additional, id)
				versions[id] = t.AuthorizationVersion
			}
		}
	}
	sort.Strings(additional)
	return append(ids, additional...), versions, nil
}
