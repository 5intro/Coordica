package app

import (
	"errors"
	"reflect"
	"strings"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// Legacy blocked reviews with no concrete issues also need evidence
// inspection before code repair; absence of a recovery hint proves nothing.
func reviewNeedsEvidenceOnly(review *domain.Review) bool {
	return review != nil && review.Verdict == "blocked" && len(review.Findings) == 0 && len(review.Issues) == 0 &&
		(review.Recovery == nil || review.Recovery.Category == "evidence_missing")
}

func repairDecisionOption(action, label, impact string) domain.RepairOption {
	return domain.RepairOption{Action: action, Label: label, Impact: impact, Available: true}
}

// repairDecision uses the same transactional task, candidate and Run facts as
// admission. It never trusts narrative review summaries to infer a successful
// check, a stop or a new permission. Unknown evidence stays unknown.
func repairDecision(tx *store.Tx, t domain.Task, p domain.Project, now time.Time) (*domain.RepairDecision, error) {
	if t.CurrentCandidateID == "" || domain.TaskFinished(t) || deliveryHolding(t) {
		return nil, nil
	}
	switch t.HoldReason {
	case "human_decision", "budget", "paused", "failure_assessment", "execution_preflight_failed":
	default:
		return nil, nil
	}
	var c domain.Candidate
	if err := tx.Get("candidate", t.CurrentCandidateID, &c); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, nil // Original missing-candidate diagnostics remain.
		}
		return nil, err
	}
	if c.State != "rejected" || c.Review == nil {
		return nil, nil // Candidate preparation and check recovery stay separate.
	}
	d := &domain.RepairDecision{TaskID: t.ID, TaskVersion: t.Version, AuthorizationVersion: t.AuthorizationVersion,
		CandidateID: c.ID, CandidateVersion: c.Version, CandidateCommit: c.Commit, SourceRunID: c.SourceRunID,
		ReviewRunID: c.Review.RunID, ReviewVerdict: c.Review.Verdict,
		RepairsUsed: t.Repairs, MaxRepairs: t.MaxRepairs, RemainingRepairs: max(t.MaxRepairs-t.Repairs, 0),
		Inbox:    t.HoldReason == "human_decision" || t.HoldReason == "budget",
		Question: "是否继续解决此固定候选的审查问题？",
	}
	finish := func(reason, message string, recommended domain.RepairOption) (*domain.RepairDecision, error) {
		d.Reason, d.Message, d.Recommendation = reason, message, recommended.Action
		d.Options = []domain.RepairOption{recommended}
		if recommended.Action != "inspect_candidate" {
			d.Options = append(d.Options, repairDecisionOption("inspect_candidate", "查看原候选与审查回执", "仅查看既有记录，不改变候选或批准。"))
		}
		d.Options = append(d.Options, repairDecisionOption("preserve_paused", "保留当前阻断或暂停", "不增加额度、不批准、不领取任务；继续保留固定候选。"))
		return d, nil
	}
	inspectTask := repairDecisionOption("inspect_task", "核对原任务", "核对授权、目标、份额及后续动作；不会自动执行。")
	inspectCandidate := repairDecisionOption("inspect_candidate", "核对原候选证据", "核对固定候选、检查和审查回执；证据复审不等于代码修复。")
	inspectRun := repairDecisionOption("inspect_run", "核对原执行停止证明", "只在 Run 页面通过原有流程核实实际进程树；不推断已经停止。")
	inspectAgent := repairDecisionOption("inspect_agent", "核对原主机与执行能力", "等待或修复原主机预检、能力与连接后重新核对；此操作不换机。")
	budget := repairDecisionOption("edit_budget", "明确批准有限修复额度", "仅调整已授权的有限额度，不立即执行；刷新后仍需显式恢复原任务。")
	runRead := func(id string) (domain.Run, error) {
		var r domain.Run
		err := tx.Get("run", id, &r)
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Run{}, nil
		}
		return r, err
	}
	source, err := runRead(c.SourceRunID)
	if err != nil {
		return nil, err
	}
	d.SourceNodeID = source.NodeID
	d.TargetNodeID, err = developmentNode(tx, t)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, err
	}
	if d.TargetNodeID == "" {
		// Historical producer identity is display information only. The strict
		// resume option below requires an existing persisted directed binding.
		d.TargetNodeID = source.NodeID
	}
	review, err := runRead(c.Review.RunID)
	if err != nil {
		return nil, err
	}
	if t.ApprovedVersion == 0 || t.AuthorizationVersion <= 0 || c.TaskID != t.ID ||
		c.AuthorizationVersion != t.AuthorizationVersion || c.PolicyVersion != p.PolicyVersion ||
		c.BaselineVersion != t.BaselineVersion || c.BaselineDigest != t.BaselineDigest ||
		c.Commit == "" || c.Review.Candidate != c.Commit {
		return finish("authorization_changed", "任务批准、候选或当前授权版本不一致，需要重新核对原合同。", inspectTask)
	}
	if err = goalAuthority(tx, &t, false); err != nil {
		var problem *domain.Error
		if !errors.As(err, &problem) && !errors.Is(err, domain.ErrNotFound) {
			return nil, err
		}
		return finish("authorization_changed", "目标、需求或基线授权已变化，不能恢复这个固定候选。", inspectTask)
	}
	if source.ID != "" && !receiptMatchesTask(source, t, p) ||
		review.ID != "" && (!receiptMatchesTask(review, t, p) || review.CandidateID != c.ID || review.Base != c.Commit ||
			review.Generation != t.Generation || !reviewEligible(t, domain.Node{ID: review.NodeID})) {
		return finish("authorization_changed", "原生产或审查回执与当前任务、授权及固定候选不匹配。", inspectTask)
	}
	d.AuthorizationCurrent = true
	// A missing or failed review process receipt cannot be inferred from the
	// presence of a negative review object, including an imported old object.
	if t.CurrentRunID != "" || t.ReservedSeconds != 0 || source.ID == "" || review.ID == "" ||
		!finishedReviewEvidence(source) || !finishedReviewEvidence(review) {
		return finish("stop_unconfirmed", "原生产或审查执行尚无完整的完成与停止证明。审查 Run 成功也只代表提交了回执。", inspectRun)
	}
	if err = requireQuiescence(tx, t.ID); err != nil {
		var problem *domain.Error
		if !errors.As(err, &problem) {
			return nil, err
		}
		return finish("stop_unconfirmed", "仍存在活动或失联的未确认停止进程，不能增加或消耗修复额度。", inspectRun)
	}
	d.StopConfirmed = true
	if source.Kind != "implement" || source.Head != c.Head || review.Kind != "review" {
		d.AuthorizationCurrent = false
		return finish("authorization_changed", "原生产或审查 Run 不是固定候选的真实来源。", inspectCandidate)
	}
	var original domain.Review
	if err = tx.Get("review_receipt", review.ID, &original); err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, err
	}
	if err != nil || !reflect.DeepEqual(original, *c.Review) {
		return finish("evidence_missing", "没有与原候选相符的独立审查提交回执。先核对证据，不生成代码返修。", inspectCandidate)
	}
	if reviewNeedsEvidenceOnly(c.Review) || reviewInputPreflightStopped(t, c, review) {
		return finish("evidence_missing", "仅缺少外部证据或审查材料，不是已证实的代码问题。请使用原候选证据核对及复审流程。", inspectCandidate)
	}
	if t.HoldReason == "failure_assessment" || c.Review.Verdict != "changes_requested" ||
		(len(c.Review.Findings) == 0 && len(c.Review.Issues) == 0) {
		return finish("failure_diagnosis", "原问题仍待诊断，尚不能确定应进行代码返修。先核对审查发现和既有诊断。", inspectTask)
	}
	if err = rejectedRepairSource(tx, t, p, c); err != nil {
		var problem *domain.Error
		if !errors.As(err, &problem) {
			return nil, err
		}
		d.AuthorizationCurrent = false
		return finish("authorization_changed", "原候选不是当前授权下可继续修复的固定输入。", inspectCandidate)
	}
	selected, err := implementationRepairCandidate(tx, t, p)
	if err != nil {
		return nil, err
	}
	if selected == nil || selected.ID != c.ID || selected.Version != c.Version || selected.Commit != c.Commit {
		d.AuthorizationCurrent = false
		return finish("authorization_changed", "下一次返修输入与当前固定候选不一致，不能继续。", inspectCandidate)
	}
	if t.CodexPilotNodeID != "" {
		return finish("authorization_changed", "旧单次执行授权不允许增加普通修复轮数；请保留原候选并核对任务授权。", inspectTask)
	}
	boundNode, err := developmentNode(tx, t)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, err
	}
	if boundNode == "" || boundNode != source.NodeID {
		return finish("inspection_required", "任务未绑定到原生产主机，不能在此决策中自动增加主机授权或换机。", inspectTask)
	}
	var node domain.Node
	if err = tx.Get("node", boundNode, &node); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return finish("execution_environment", "原开发节点当前不可核对；保留原候选。", inspectAgent)
		}
		return nil, err
	}
	if node.Revoked || !nodeAllows(node, t.Tool, "implement") {
		return finish("authorization_changed", "原开发主机或工具的调度授权已撤销或停用。", inspectAgent)
	}
	settings, err := automation(tx)
	if err != nil {
		return nil, err
	}
	_, _, compatible := taskExecution(node, t.Tool, settings)
	age := now.Sub(node.LastSeen)
	if !compatible || !available(node.Capabilities, t.Tool) || !executionPreflightReady(node, t.Tool, "implement") ||
		!nodeDeliveryEligible(p, node) || age < 0 || age > 30*time.Second || node.LastSeen.IsZero() {
		return finish("execution_environment", "原开发主机离线、能力/交付资格不符或执行预检未通过。请先核对原主机。", inspectAgent)
	}
	if err = requirePreflightResume(tx, t, now); err != nil {
		var problem *domain.Error
		if !errors.As(err, &problem) {
			return nil, err
		}
		return finish("execution_environment", "原执行角色的预检需要重新核对通过。", inspectAgent)
	}
	if issue, err := repositoryIssue(tx); err != nil {
		return nil, err
	} else if issue != nil {
		return finish("repository_unavailable", "仓库网络或访问检查仍未恢复，请先核对原仓库。", inspectTask)
	}
	for _, id := range t.Dependencies {
		var dep domain.Task
		if err = tx.Get("task", id, &dep); err != nil && !errors.Is(err, domain.ErrNotFound) {
			return nil, err
		}
		if err != nil || (dep.State != "integrated" && dep.State != "verified") {
			return finish("inspection_required", "上游任务尚未完成；不能跳过依赖恢复。", inspectTask)
		}
	}
	if p.Paused {
		return finish("inspection_required", "项目仍已暂停；核对原任务后通过项目控制恢复。", inspectTask)
	}
	if taskTimeExhausted(tx, t) {
		return finish("time_budget_exhausted", "任务累计执行时限用尽；仅可明确修订实际阻断的时限，已用量不变。",
			repairDecisionOption("edit_budget", "明确修订累计执行时限", "只变更显式确认的累计时限，保留已用量和修复次数；仍需刷新后明确恢复。"))
	}
	if err = goalGate(tx, &t, false); err != nil {
		var problem *domain.Error
		if !errors.As(err, &problem) {
			return nil, err
		}
		return finish("inspection_required", "当前目标剩余预算或准入条件不足；请核对原目标。", inspectTask)
	}
	if t.MaxRepairs == 0 && t.Repairs == 0 {
		return finish("repair_limit_zero", "原任务的自动修复上限为零，现有批准没有返修额度。审查 Run 成功仅表示提交了回执。", budget)
	}
	if d.RemainingRepairs == 0 {
		if d.MaxRepairs >= domain.MaxOwnerTaskRepairs {
			return finish("repair_budget_exhausted", "已达到允许的修复轮数上限，不能继续加额。", inspectTask)
		}
		return finish("repair_budget_exhausted", "原候选需要实际代码修改，但现有有限修复次数已用尽。", budget)
	}
	return finish("repair_available", "原候选存在审查提出的实际修改项，已有原机返修额度。审查 Run 成功仅表示提交了回执。",
		repairDecisionOption("resume", "原主机继续修复此固定候选", "显式恢复将消耗一次现有修复额度，保留原任务、授权及候选；由原主机按现有调度再次领取。"))
}

// Snapshot reconstruction covers legacy stopped tasks without migrating or
// rewriting the historical task/decision tables.
func projectRepairDecisions(tx *store.Tx, snapshot *domain.Snapshot, now time.Time) error {
	if snapshot.Project == nil {
		return nil
	}
	for _, t := range snapshot.Tasks {
		d, err := repairDecision(tx, t, *snapshot.Project, now)
		if err != nil {
			return err
		}
		if d != nil {
			if snapshot.RepairDecisions == nil {
				snapshot.RepairDecisions = map[string]domain.RepairDecision{}
			}
			snapshot.RepairDecisions[t.ID] = *d
		}
	}
	return nil
}

// Recheck the complete optimistic fence inside the resume transaction. The
// original generic endpoint remains available to older clients, with all its
// original gates. This stronger form is used by the exact repair decision UI.
func validateRepairResumeFence(tx *store.Tx, t domain.Task, fence *domain.RepairCandidateFence, now time.Time) (*domain.RepairDecision, error) {
	p, err := getProject(tx)
	if err != nil {
		return nil, err
	}
	d, err := repairDecision(tx, t, p, now)
	if err != nil {
		return nil, err
	}
	if d == nil || fence.CandidateID == "" || fence.CandidateID != d.CandidateID || fence.CandidateVersion != d.CandidateVersion ||
		fence.CandidateCommit != d.CandidateCommit || fence.AuthorizationVersion != d.AuthorizationVersion ||
		fence.ReviewRunID == "" || fence.ReviewRunID != d.ReviewRunID || fence.TargetNodeID == "" || fence.TargetNodeID != d.TargetNodeID {
		return nil, domain.Fail("version_conflict", "原候选、授权、审查回执或开发主机已变化，请刷新决策详情。")
	}
	if d.Reason != "repair_available" || !d.AuthorizationCurrent || !d.StopConfirmed {
		return nil, domain.Fail("conflict", d.Message)
	}
	return d, nil
}

func (s *Service) retireRepairDecisions(tx *store.Tx, a Actor, t domain.Task, d *domain.RepairDecision) error {
	all, err := store.List[domain.Decision](tx, "decision")
	if err != nil {
		return err
	}
	for _, old := range all {
		if old.Status != "open" || old.SourceKind != "task" || old.SourceID != t.ID || old.DocumentVersion != t.GoalVersion ||
			old.SourceVersion > t.Version || !strings.Contains("|human_decision|budget|", "|"+old.Kind+"|") {
			continue
		}
		old.Status, old.Resolution = "resolved", "Owner 显式恢复原固定候选并消耗既有修复额度（无新增授权）"
		old.Version++
		if err = tx.Put("decision", old.ID, old); err != nil {
			return err
		}
		if err = s.audit(tx, a, "decision.repair_resumed", old.ID, d.CandidateID); err != nil {
			return err
		}
	}
	return s.audit(tx, a, "task.fixed_repair_resumed", t.ID, d.CandidateID+" "+d.CandidateCommit+" "+d.TargetNodeID)
}

// The legacy direct resume route may still queue a previously authorized
// directed repair without the optional UI fence, but it must not consume a
// repair on a missing source/review receipt or an already superseded input.
func requireDirectedReviewRepairSource(tx *store.Tx, t domain.Task, p domain.Project, c domain.Candidate) error {
	if err := rejectedRepairSource(tx, t, p, c); err != nil {
		return err
	}
	var source, review domain.Run
	if err := tx.Get("run", c.SourceRunID, &source); err != nil {
		return err
	}
	if err := tx.Get("run", c.Review.RunID, &review); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Fail("conflict", "缺少原独立审查执行回执")
		}
		return err
	}
	if !finishedReviewEvidence(review) || review.Kind != "review" || review.Base != c.Commit ||
		review.CandidateID != c.ID || review.Generation != t.Generation || !receiptMatchesTask(review, t, p) ||
		!reviewEligible(t, domain.Node{ID: review.NodeID}) {
		return domain.Fail("conflict", "原审查未提交匹配的独立完成和停止证明")
	}
	if reviewInputPreflightStopped(t, c, review) {
		return domain.Fail("conflict", "审查材料失败应修复原候选证据，而非生成代码返修")
	}
	var old domain.Review
	if err := tx.Get("review_receipt", review.ID, &old); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Fail("conflict", "缺少原独立审查提交证据")
		}
		return err
	}
	if !reflect.DeepEqual(old, *c.Review) {
		return domain.Fail("conflict", "原审查提交回执不一致")
	}
	target, err := developmentNode(tx, t)
	if err != nil {
		return err
	}
	if target == "" || target != source.NodeID {
		return domain.Fail("authorization_changed", "原定向主机不匹配，请核对固定候选移交")
	}
	selected, err := implementationRepairCandidate(tx, t, p)
	if err != nil {
		return err
	}
	if selected == nil || selected.ID != c.ID || selected.Version != c.Version || selected.Commit != c.Commit {
		return domain.Fail("candidate_changed", "待修复固定候选已变化")
	}
	return nil
}
