package app

import (
	"errors"
	"regexp"
	"sort"

	"coordica/internal/domain"
	"coordica/internal/store"
)

const maxLeaderBusinessFacts = 12
const maxLeaderBusinessIDsPerFact = 8
const maxLeaderBusinessIDsPerPage = 128

var leaderBusinessObjectID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

type businessFacts struct {
	progress     *domain.LeaderBusinessProgress
	remainingIDs *int
}

func (b businessFacts) add(kind, label string, count int, objectKind string, ids ...string) {
	if len(b.progress.Facts) >= maxLeaderBusinessFacts {
		return
	}
	f := domain.LeaderBusinessFact{Kind: kind, Label: label, Count: count, ObjectKind: objectKind}
	seen := map[string]bool{}
	for _, id := range ids {
		if *b.remainingIDs <= 0 || len(f.ObjectIDs) >= maxLeaderBusinessIDsPerFact {
			break
		}
		if !leaderBusinessObjectID.MatchString(id) || seen[id] {
			continue
		}
		seen[id] = true
		f.ObjectIDs = append(f.ObjectIDs, id)
		(*b.remainingIDs)--
	}
	b.progress.Facts = append(b.progress.Facts, f)
}
func (b businessFacts) count(kind, label string, count int) {
	if count > 0 {
		b.add(kind, label, count, "")
	}
}

func projectLeaderBusiness(tx *store.Tx, heads []domain.LeaderExecution) error {
	remaining := maxLeaderBusinessIDsPerPage
	for i := range heads {
		head := &heads[i]
		progress := &domain.LeaderBusinessProgress{Summary: businessSummary(*head), Facts: []domain.LeaderBusinessFact{}}
		head.Business = progress
		// Selecting an old attempt never borrows the current run's inputs,
		// output or later decisions. Historical facts require exact evidence.
		if head.State == "history_only" || head.State == "history_unavailable" {
			continue
		}
		b := businessFacts{progress, &remaining}
		if head.Ref.Kind == "initialization" {
			if err := initializationBusiness(tx, *head, b); err != nil {
				return err
			}
		} else {
			if err := planningBusiness(tx, *head, b); err != nil {
				return err
			}
		}
	}
	return nil
}

func businessSummary(head domain.LeaderExecution) string {
	if head.State == "history_only" || head.State == "history_unavailable" {
		return "历史活动记录；当时业务状态不可核实"
	}
	topic := "目标与工作拆分"
	switch {
	case head.Ref.Kind == "initialization":
		topic = "项目初始化与协作基线"
	case head.Purpose == domain.ConsultationPurpose:
		topic = "咨询请求"
	case head.Purpose == domain.DocumentProposalPurpose:
		topic = "需求文档补充"
	case head.Purpose == domain.FailureRecoveryPurpose:
		topic = "任务故障诊断"
	case head.SourceKind == "requirement_change" || head.Purpose == requirementPurpose:
		topic = "需求变更评估"
	case head.SourceKind == "scope_request":
		topic = "任务范围评估"
	}
	suffix := "；业务状态尚未核实"
	switch head.State {
	case "queued":
		suffix = "；已登记，等待处理"
	case "running":
		suffix = "；中心记录运行中，下列为已记录事实"
	case "pending_result":
		suffix = "；中心已收到结构化结果，等待应用核对"
	case "succeeded", "completed":
		if head.Settled && head.TreeStopped {
			suffix = "；中心已记录本轮结果（不等于交付完成）"
		} else {
			suffix = "；状态记录存在，执行停止或结算未核实"
		}
	case "unknown_live":
		suffix = "；原执行停止未确认，阻止继续处理"
	case "cancel_requested":
		suffix = "；正在等待原执行确认停止"
	case "failed":
		suffix = "；本轮未完成，等待排查或授权"
	case "stopped", "cancelled", "canceled":
		suffix = "；原执行已停止或取消"
	case "stale", "superseded":
		suffix = "；输入或授权已变化，旧结果不再适用"
	}
	return topic + suffix
}

func initializationBusiness(tx *store.Tx, head domain.LeaderExecution, b businessFacts) error {
	v, err := initialization(tx)
	if err != nil {
		return err
	}
	if v.OperationID != head.Ref.ID || v.OperationGeneration != head.Ref.Generation {
		return nil
	}
	if src := v.SourceRequirement; src != nil {
		b.add("input_requirement", "初始化绑定的需求", 1, "requirement", src.ID)
	}
	// These counts are from the validated, persisted initialization result,
	// never from an event's tool text, nor a more recent attempt.
	r := v.Result
	if head.State != "completed" || !head.Settled || !head.TreeStopped || r == nil ||
		r.OperationID != head.Ref.ID || r.Generation != head.Ref.Generation || r.InitializationVersion != head.Ref.InputVersion {
		return nil
	}
	b.count("analysis_observations", "已记录分析证据条目（非独立复验）", len(r.Facts))
	b.count("questions", "待澄清问题", len(r.Questions))
	b.count("baseline_checks", "协作基线中的检查定义", len(r.Baseline.Checks))
	if r.Ready {
		if v.AgreementRevision == nil && v.Status == "initialized" && v.ApprovedVersion == v.Version && v.ApprovedDigest != "" && v.ApprovedDigest == v.Digest {
			b.add("baseline_confirmed", "Owner 已确认本轮协作基线", 0, "")
		} else {
			b.add("baseline_proposed", "本轮协作基线已形成，确认状态请核对当前文档", 0, "")
		}
	} else {
		b.add("baseline_interview", "仍需澄清，未形成已确认基线", 0, "")
	}
	return nil
}

func planningBusiness(tx *store.Tx, head domain.LeaderExecution, b businessFacts) error {
	var r domain.PlanningRun
	if err := tx.Get("planning_run", head.Ref.ID, &r); err != nil {
		return err
	}
	if r.Generation != head.Ref.Generation || r.DocumentVersion != head.Ref.InputVersion || r.Version != head.Version {
		return nil
	}
	if r.Purpose == domain.ConsultationPurpose {
		// No consultation text, recipient, private reasoning or result body.
		if r.ConversationID != "" {
			b.add("input_conversation", "本轮绑定咨询", 1, "conversation", r.ConversationID)
		}
		return nil
	}
	if err := planningBusinessInputs(tx, r, b); err != nil {
		return err
	}
	count, decisions, err := store.LeaderOpenDecisionRefs(tx, r.ID, r.Version, r.DocumentVersion, r.AuthorizationVersion, maxLeaderBusinessIDsPerFact)
	if err != nil {
		return err
	}
	if count > 0 {
		b.add("open_decisions", "本轮当前待处理决策（中心已登记）", count, "decision", decisions...)
	}
	// A delegated draft may have committed while the Leader is still
	// running. Its own Center record, not the surrounding turn, proves it.
	if r.Purpose == domain.DocumentProposalPurpose || ordinaryDocumentRun(r) {
		if err := businessDocumentResult(tx, r, b); err != nil {
			return err
		}
	}
	if !r.TreeStopped || !r.Settled || r.State != "pending_result" && r.State != "succeeded" {
		return nil
	}
	if r.State == "pending_result" {
		b.add("structured_result", "结果已解析，未通过应用事务或授权核对", 0, "")
	} else {
		b.add("recorded_result", "本轮结果已由中心记录，不代表项目交付", 0, "")
	}
	if r.Purpose == domain.DocumentProposalPurpose {
		return nil
	}
	if p := r.PendingResult; p != nil {
		b.count("proposed_tasks", "结构化任务提案（不等于已派发）", len(p.Tasks))
		b.count("proposed_scopes", "范围调整提案（不等于授权）", len(p.Scopes))
		b.count("clarifications", "结构化待澄清项", len(p.MissingItems)+len(p.Clarifications))
		b.count("proposed_decisions", "需决策提案", len(p.MajorDecisions))
	}
	if p := r.RequirementResult; p != nil {
		b.count("proposed_updates", "需求关联任务更新提案", len(p.Updates))
		b.count("proposed_tasks", "需求新增任务提案", len(p.Tasks))
		b.count("proposed_decisions", "需决策提案", len(p.MajorDecisions))
	}
	if p := r.FailureResult; p != nil {
		b.count("proposed_tasks", "故障后续任务提案", len(p.Tasks))
		// Never surface model-supplied reasons or free-form action strings.
		switch p.Action {
		case "repair_current":
			b.add("recovery_proposal", "建议修复当前任务（以中心授权为准）", 0, "")
		case "retry_review_input", "retry_review_evidence", "retry_validation":
			b.add("recovery_proposal", "建议重新核对（以中心授权为准）", 0, "")
		case "follow_up":
			b.add("recovery_proposal", "建议后续任务（以中心授权为准）", 0, "")
		case "needs_owner":
			b.add("recovery_proposal", "建议 Owner 决策", 0, "")
		}
	}
	// Only applied results can refer to actual tasks. Current state and
	// names are deliberately left to the existing authorized task query.
	if r.State == "succeeded" {
		ids := []string{}
		seen := map[string]bool{}
		for _, id := range r.TaskIDs {
			if seen[id] {
				continue
			}
			seen[id] = true
			var task domain.Task
			if err := tx.Get("task", id, &task); err != nil {
				if errors.Is(err, domain.ErrNotFound) {
					continue
				}
				return err
			}
			if task.ID == id {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			b.add("recorded_tasks", "本轮中心记录的任务关联（不表示完成）", len(ids), "task", ids...)
		}
	}
	return nil
}

func planningBusinessInputs(tx *store.Tx, r domain.PlanningRun, b businessFacts) error {
	ids := make([]string, 0, len(r.RequirementRevisions))
	for id := range r.RequirementRevisions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if len(ids) > 0 {
		b.add("input_requirements", "本轮绑定的需求引用", len(ids), "requirement", ids...)
	}
	if r.RequirementChangeID != "" {
		b.add("input_requirement_change", "本轮需求变更评估", 1, "requirement_change", r.RequirementChangeID)
		var change domain.RequirementChange
		if err := tx.Get("requirement_change", r.RequirementChangeID, &change); err != nil {
			if !errors.Is(err, domain.ErrNotFound) {
				return err
			}
		} else if change.ID == r.RequirementChangeID && change.RequirementID != "" {
			b.add("input_requirement", "变更涉及的需求记录", 1, "requirement", change.RequirementID)
		}
	}
	if r.ScopeRequestID != "" {
		b.add("input_scope", "本轮范围评估请求", 1, "scope_request", r.ScopeRequestID)
		var scope domain.ScopeAssessment
		if err := tx.Get("scope_request", r.ScopeRequestID, &scope); err != nil {
			if !errors.Is(err, domain.ErrNotFound) {
				return err
			}
		} else if scope.ID == r.ScopeRequestID && scope.TaskID != "" {
			b.add("input_task", "范围评估关联任务", 1, "task", scope.TaskID)
		}
	}
	if r.FailureAssessmentID != "" {
		b.add("input_failure", "本轮故障诊断记录", 1, "failure_assessment", r.FailureAssessmentID)
		var failure domain.FailureAssessment
		if err := tx.Get("failure_assessment", r.FailureAssessmentID, &failure); err != nil {
			if !errors.Is(err, domain.ErrNotFound) {
				return err
			}
		} else if failure.ID == r.FailureAssessmentID && failure.SourceTask.ID != "" {
			b.add("input_task", "故障诊断关联任务", 1, "task", failure.SourceTask.ID)
		}
	}
	if r.DocumentBinding != nil && r.DocumentBinding.Source.ID != "" && len(ids) == 0 {
		b.add("input_requirement", "文档补充绑定需求", 1, "requirement", r.DocumentBinding.Source.ID)
	}
	return nil
}

func businessDocumentResult(tx *store.Tx, r domain.PlanningRun, b businessFacts) error {
	if !ordinaryDocumentRun(r) && r.Purpose != domain.DocumentProposalPurpose {
		return nil
	}
	var doc domain.DocumentProposal
	id := "doc_" + Hash(r.ID)
	if err := tx.Get("document_proposal", id, &doc); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		return err
	}
	if doc.ID != id || doc.LeaderRunID != r.ID || doc.LeaderGeneration != r.Generation ||
		doc.LeaderAttempt != r.Attempt || doc.GoalVersion != r.DocumentVersion ||
		doc.AuthorizationVersion != r.AuthorizationVersion || doc.BaselineVersion != r.BaselineVersion ||
		doc.BaselineDigest != r.BaselineDigest {
		return nil
	}
	if r.DocumentBinding != nil && (doc.Source != r.DocumentBinding.Source || doc.BaseDocumentVersion != r.DocumentBinding.BaseDocumentVersion) {
		return nil
	}
	if doc.Source.ID == "" || doc.Source.ContentRevision < 1 || r.RequirementRevisions[doc.Source.ID] != doc.Source.ContentRevision {
		return nil
	}

	label := "已形成文档补充提案"
	switch doc.State {
	case "accepted":
		label = "关联文档提案当前已获接受"
	case "returned":
		label = "关联文档提案当前已退回"
	default:
		label = "已形成文档补充提案，确认状态以当前文档为准"
	}
	b.add("document_proposal", label, 1, "document_proposal", doc.ID)
	return nil
}
