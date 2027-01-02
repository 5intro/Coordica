package app

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func updateID(id string) string {
	if id == "project" {
		return id
	}
	for _, prefix := range []string{"task_", "run_", "cand_", "op_", "check_", "plan_", "init_"} {
		if strings.HasPrefix(id, prefix) && len(id) == len(prefix)+32 {
			if _, e := hex.DecodeString(id[len(prefix):]); e == nil {
				return id
			}
		}
	}
	return ""
}
func updateState(state string) string {
	switch state {
	case "active", "ready", "running", "succeeded", "failed", "stopped", "lost", "unknown_live", "queued", "cancel_requested", "pending_result", "completed", "accepted", "ready_to_land", "prechecking", "validating", "reviewing", "landing", "reconciling", "rejected", "invalidated", "landed", "prepared", "unknown", "dispatching", "needs_attention", "test", "branch", "pr", "review_wait", "merge", "merged", "waiting":
		return state
	}
	return ""
}
func updateIssue(code, kind, id, task, state, message, impact, action string) domain.UpdateIssue {
	return domain.UpdateIssue{Code: code, Kind: kind, ID: updateID(id), TaskID: updateID(task), State: updateState(state), Message: message, Impact: impact, Action: action}
}

const preserveImpact = "保留原身份、固定候选、授权、检查与审查历史；不触发发布、合并、拒绝或重新派发。"
const inspectCandidateAction = "查看原任务与候选证据；核对或恢复缺失材料后重新预检，不要删除或拒绝候选。"

// UpdateReadiness is observational. The final invocation must happen while
// admissions are frozen and embedded Runner maintenance is confirmed. A
// paused project alone does not prove stopped executions or receipts.
func (s *Service) collectUpdateReadiness(ctx context.Context, phase string, preserve bool) (domain.UpdateReadiness, []updateMaterialCheck) {
	var checks []updateMaterialCheck
	r := domain.UpdateReadiness{Phase: phase, CheckedAt: s.Now(), Blockers: []domain.UpdateIssue{}, Notices: []domain.UpdateIssue{}}
	block := func(code, kind, id, task, state, msg, impact, action string) {
		r.Blockers = append(r.Blockers, updateIssue(code, kind, id, task, state, msg, impact, action))
	}
	err := s.DB.View(ctx, func(tx *store.Tx) error {
		p, err := getProject(tx)
		hasProject := err == nil
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if hasProject && !p.Paused {
			block("project_not_paused", "project", p.ID, "", "active", "项目尚未持久暂停。", "更新期间仍可能产生新执行。", "暂停项目并等待执行停止，再重新预检。")
		}
		pending, e := publicationRevocationsPending(tx)
		if e != nil {
			return e
		}
		if pending {
			revocations, e := store.List[pullReviewRevocation](tx, "pull_review_revocation")
			if e != nil {
				return e
			}
			seen := map[string]bool{}
			add := func(id, task string) {
				if seen[id] {
					return
				}
				seen[id] = true
				block("publication_reconciliation", "publication", id, task, "", "存在待核对或待撤销的远端审查/发布状态。", "无法证明远端发布边界已稳定。", "先在发布诊断中核对原记录与远端回执。")
			}
			for _, v := range revocations {
				add(v.CandidateID, v.TaskID)
			}
			bindings, e := store.List[pullRequestBinding](tx, "pull_request")
			if e != nil {
				return e
			}
			for _, b := range bindings {
				if b.ReviewState != "success" && b.DesiredReview != "success" {
					continue
				}
				var c domain.Candidate
				if e = tx.Get("candidate", b.CandidateID, &c); e != nil {
					return e
				}
				if c.State != "landed" {
					add(c.ID, c.TaskID)
				}
			}
			if len(seen) == 0 {
				add("", "")
			}
		}
		runs, e := store.List[domain.Run](tx, "run")
		if e != nil {
			return e
		}
		for _, run := range runs {
			switch run.State {
			case "succeeded", "failed", "stopped", "lost":
				if run.Quiescent {
					continue
				}
			}
			code, msg := "run_active", "仍有未结束的任务执行。"
			if !run.Quiescent && (run.State == "lost" || run.State == "failed" || run.State == "stopped" || run.State == "succeeded") {
				code, msg = "run_stop_unconfirmed", "执行树尚无正向停止证据。"
			}
			block(code, "run", run.ID, run.TaskID, run.State, msg, "可能仍持有工作区或产生回执。", "等待原执行完成，或由原主机确认执行树实际停止。")
		}
		planning, e := store.List[domain.PlanningRun](tx, "planning_run")
		if e != nil {
			return e
		}
		for _, run := range planning {
			if !run.Settled || !run.TreeStopped {
				block("leader_unsettled", "planning_run", run.ID, "", run.State, "Leader 任务尚未完成停止和结算。", "可能仍有未交接的规划结果。", "等待 Leader 停止与结算；核对原执行记录。")
			}
		}
		ops, e := store.List[domain.InitializationOperation](tx, "initialization_operation")
		if e != nil {
			return e
		}
		for _, op := range ops {
			if !op.Settled || !op.TreeStopped {
				block("initialization_unsettled", "initialization_operation", op.ID, "", op.State, "初始化任务尚未确认停止和结算。", "初始化结果可能尚未交接。", "等待初始化停止与结算，核对原记录。")
			}
		}
		intents, e := store.List[domain.Intent](tx, "intent")
		if e != nil {
			return e
		}
		for _, in := range intents {
			switch in.State {
			case "prepared", "unknown", "dispatching", "needs_attention":
				var c domain.Candidate
				if e := tx.Get("candidate", in.CandidateID, &c); e != nil && !errors.Is(e, domain.ErrNotFound) {
					return e
				}
				block("publication_intent_unreconciled", "intent", in.ID, c.TaskID, in.State, "远端写入意图尚未完成对账。", "不能证明原发布结果；重复写入可能产生副作用。", "仅核对原意图和远端事实，不能重发、强制合并或删除意图。")
			}
		}
		bindings, e := store.List[nodeDeliveryBinding](tx, "node_delivery")
		if e != nil {
			return e
		}
		for _, b := range bindings {
			if (b.Phase == "merged" || b.Phase == "failed") && b.LastReceipt != nil && b.LastReceipt.Evidence != nil && b.LastReceipt.Evidence.Quiescent {
				continue
			}
			{
				block("node_delivery_unsettled", "node_delivery", b.Grant.CandidateID, b.Grant.TaskID, b.Phase, "仍存在节点交付授权或待交接回执。", "原节点可能仍有本地或远端交付动作。", "等待原节点回执对账，保留原交付记录。")
			}
		}
		candidates, e := store.List[domain.Candidate](tx, "candidate")
		if e != nil {
			return e
		}
		for _, c := range candidates {
			if c.State == "rejected" && c.Commit == "" && !c.PreparationStopped {
				block("candidate_preparation_stop_unconfirmed", "candidate", c.ID, c.TaskID, c.State, "原候选准备执行树尚无正向停止证据。", preserveImpact, "核对原准备过程实际停止证据，不删除候选或重新派发。")
				continue
			}
			switch c.State {
			case "landed", "rejected", "invalidated":
				continue
			}
			if c.State != "accepted" && c.State != "ready_to_land" {
				block("candidate_not_stationary", "candidate", c.ID, c.TaskID, c.State, "候选尚处于未结交付阶段。", preserveImpact, inspectCandidateAction)
				continue
			}
			if !preserve {
				block("supervisor_backup_unverified", "candidate", c.ID, c.TaskID, c.State, "静止候选存在，但监督器尚无已核实的候选保全与回滚能力。", preserveImpact, "保留候选，核对监督器版本或使用官方维护说明；不要清空候选。")
				continue
			}
			if !hasProject || domain.GitHubPublication(p) || c.DeliveryMigration != nil || c.NodeDelivery != nil || c.PullRequest != nil {
				block("candidate_delivery_compatibility", "candidate", c.ID, c.TaskID, c.State, "当前候选的交付协议或关联远端记录未纳入静止候选升级兼容范围。", preserveImpact, inspectCandidateAction)
				continue
			}
			m := updateMaterialCheck{Issue: updateIssue("candidate_material_missing", "candidate", c.ID, c.TaskID, c.State, "原始代码交付材料缺失或摘要不一致。", preserveImpact, inspectCandidateAction), Fence: []any{p, c}}
			code, e := s.stationaryUpdateCandidate(tx, p, c, &m)
			if e != nil {
				return e
			}
			if code != "" {
				msg := "固定候选的原始材料、授权或检查证据不能完整核实。"
				if code == "candidate_material_missing" {
					msg = "原始代码交付材料缺失或摘要不一致。"
				}
				block(code, "candidate", c.ID, c.TaskID, c.State, msg, preserveImpact, inspectCandidateAction)
				continue
			}
			checks = append(checks, m)
			r.Notices = append(r.Notices, updateIssue("candidate_preserved", "candidate", c.ID, c.TaskID, c.State, "现有静止候选证据预检通过；仍需核实目标构建兼容性、完整备份与启动见证。", preserveImpact, "保持项目暂停；新版启动后核对原记录，确认后再恢复业务执行。"))
		}
		tasks, e := store.List[domain.Task](tx, "task")
		if e != nil {
			return e
		}
		for _, task := range tasks {
			if task.DeliveryOutcome == nil || !task.DeliveryOutcome.Holding {
				continue
			}
			if !preserve {
				block("supervisor_backup_unverified", "task", task.ID, task.ID, task.State, "受阻或部分成果已保留，但监督器缺少已核实的保全与回滚能力。", preserveImpact, "保留原交付回执和材料，核对监督器版本与官方维护说明。")
				continue
			}
			m := updateMaterialCheck{Issue: updateIssue("delivery_outcome_material_missing", "task", task.ID, task.ID, task.State, "原已接收成果材料缺失或摘要不一致。", preserveImpact, "核对原任务交付材料，不重新派发。"), Fence: []any{p, task}}
			code, e := s.stationaryUpdateOutcome(tx, p, task, &m)
			if e != nil {
				return e
			}
			if code != "" {
				msg := "原交付回执、停止证据或授权不能完整核对。"
				if code == "delivery_outcome_material_missing" {
					msg = "原已接收成果材料缺失或摘要不一致。"
				}
				if code == "delivery_outcome_unsettled" {
					msg = "原交付仍有未结续作或领取授权，需要先核对。"
				}
				block(code, "task", task.ID, task.ID, task.State, msg, preserveImpact, "核对原任务交付、执行停止或快照记录；不要重新派发或清除成果。")
				continue
			}
			checks = append(checks, m)
			r.Notices = append(r.Notices, updateIssue("delivery_outcome_preserved", "task", task.ID, task.ID, task.State, "已保留的受阻或部分交付证据预检通过；要求目标构建支持同一交付契约，并完成备份和启动见证。", preserveImpact, "保持项目暂停，升级后核对原结果及原主机，再按原授权明确续作。"))
		}
		slots, e := store.List[dshFollowupSlotRecord](tx, dshFollowupSlot)
		if e != nil {
			return e
		}
		if len(slots) != 0 {
			block("dsh_followup_unsupported", "runtime", "", "", "", "当前跟进执行记录尚不支持在线更新。", "无法验证原生跟进进程的完整停止和恢复语义。", "保留跟进记录，等待兼容维护路径。")
		}
		return nil
	})
	if err != nil {
		block("readiness_unavailable", "system", "", "", "", "无法读取完整更新预检记录。", "不能安全证明现有工作已停止。", "刷新或诊断 Center 数据状态；不要强制升级。")
	}
	r.Ready = len(r.Blockers) == 0
	return r, checks
}

// Direct-mode stationary candidates may be preserved as data, never as an
// execution grant. Only exact current source material and, for a fixed
// candidate, positive registered validation and archived review permit this.
func (s *Service) stationaryUpdateCandidate(tx *store.Tx, p domain.Project, c domain.Candidate, m *updateMaterialCheck) (string, error) {
	var t domain.Task
	if e := tx.Get("task", c.TaskID, &t); e != nil {
		if errors.Is(e, domain.ErrNotFound) {
			return "candidate_authority_mismatch", nil
		}
		return "", e
	}
	if t.CurrentCandidateID != c.ID || t.CurrentRunID != "" || t.State != "awaiting_integration" || t.ApprovedVersion == 0 || t.ReservedSeconds != 0 ||
		c.AuthorizationVersion != t.AuthorizationVersion || c.PolicyVersion != p.PolicyVersion || c.BaselineVersion != t.BaselineVersion || c.BaselineDigest != t.BaselineDigest {
		return "candidate_authority_mismatch", nil
	}
	for _, oid := range []string{c.Base, c.Head} {
		if _, e := gitops.ParseOID(oid); e != nil {
			return "candidate_evidence_mismatch", nil
		}
	}
	var source domain.Run
	if e := tx.Get("run", c.SourceRunID, &source); e != nil {
		if errors.Is(e, domain.ErrNotFound) {
			return "candidate_evidence_mismatch", nil
		}
		return "", e
	}
	proof, sourceBaseOK := candidateSourceBaseProof(tx, source, c)
	if source.Kind != "implement" || source.ID != c.SourceRunID || !sourceBaseOK || source.Head != c.Head || !receiptMatchesTask(source, t, p) || !finishedReviewEvidence(source) {
		return "candidate_evidence_mismatch", nil
	}
	var artifact domain.Artifact
	if e := tx.Get("candidate_artifact", c.ID, &artifact); e != nil {
		if errors.Is(e, domain.ErrNotFound) {
			return "candidate_material_missing", nil
		}
		return "", e
	}
	if !updateArtifactIdentityValid(artifact, source.ID) {
		return "candidate_material_missing", nil
	}
	m.Artifact = &artifact
	m.Fence = append(m.Fence, t, source, artifact)
	m.Fence = append(m.Fence, proof...)
	seen := map[string]bool{artifact.ID: true}
	for _, evidence := range proof {
		if ar, ok := evidence.(domain.Artifact); ok && !seen[ar.ID] {
			if !updateArtifactIdentityValid(ar, ar.RunID) {
				return "candidate_material_missing", nil
			}
			seen[ar.ID] = true
			m.PriorArtifacts = append(m.PriorArtifacts, ar)
		}
	}
	if c.State == "accepted" {
		if c.Commit != "" || c.Main != "" || c.Review != nil || c.CheckRunID != "" {
			return "candidate_evidence_mismatch", nil
		}
		return "", nil
	}
	for _, oid := range []string{c.Commit, c.Main} {
		if _, e := gitops.ParseOID(oid); e != nil {
			return "candidate_evidence_mismatch", nil
		}
	}
	m.Commits = []string{c.Commit, c.Main}

	if c.Review == nil || c.Review.Candidate != c.Commit || c.Review.Verdict != "approve" || c.CheckPlan == nil {
		return "candidate_evidence_mismatch", nil
	}
	evidence, e := fixedReviewEvidenceBounded(tx, t, p, &c, 0, 0)
	if e != nil {
		return "", e
	}
	if evidence == nil || evidence.Source == nil || evidence.Validation == nil || len(evidence.Missing) > 0 {
		return "candidate_evidence_mismatch", nil
	}
	var review domain.Run
	if e = tx.Get("run", c.Review.RunID, &review); e != nil {
		if errors.Is(e, domain.ErrNotFound) {
			return "candidate_evidence_mismatch", nil
		}
		return "", e
	}
	if review.Kind != "review" || review.Base != c.Commit || review.CandidateID != c.ID || !receiptMatchesTask(review, t, p) || !finishedReviewEvidence(review) {
		return "candidate_evidence_mismatch", nil
	}
	var archived domain.Review
	if e = tx.Get("review_receipt", review.ID, &archived); e != nil {
		if errors.Is(e, domain.ErrNotFound) {
			return "candidate_evidence_mismatch", nil
		}
		return "", e
	}
	if !reflect.DeepEqual(archived, *c.Review) {
		return "candidate_evidence_mismatch", nil
	}
	var validation domain.Run
	if e = tx.Get("run", c.CheckRunID, &validation); e != nil {
		return "", e
	}
	m.Fence = append(m.Fence, evidence, validation, review, archived)
	return "", nil
}

// Existing callers that cannot establish supervisor compatibility remain
// fail-closed. The activation entry provides an independently verified flag.
func (s *Service) UpdateReady(ctx context.Context, preserve ...bool) error {
	r := s.UpdateReadiness(ctx, "activation", len(preserve) > 0 && preserve[0], true)
	if !r.Ready {
		return &domain.UpdateBlocked{Readiness: r}
	}
	return nil
}

// A held typed delivery may have no Candidate at all. Its static disposition
// is itself protected authority; only a compatible target may reopen it.
func (s *Service) stationaryUpdateOutcome(tx *store.Tx, p domain.Project, t domain.Task, m *updateMaterialCheck) (string, error) {
	o := t.DeliveryOutcome
	if o == nil || !o.Holding {
		return "delivery_outcome_evidence_mismatch", nil
	}
	if t.CurrentRunID != "" || t.ReservedSeconds != 0 || o.ResumeAuthorized || (o.ContinuationState != "waiting" && o.ContinuationState != "waiting_no_diff_evidence") || t.ScopeContinuation != nil {
		return "delivery_outcome_unsettled", nil
	}
	var source domain.Run
	if e := tx.Get("run", o.SourceRunID, &source); e != nil {
		if errors.Is(e, domain.ErrNotFound) {
			return "delivery_outcome_evidence_mismatch", nil
		}
		return "", e
	}
	if source.ID != o.SourceRunID || source.Kind != "implement" || source.NodeID != o.OriginalNodeID || source.Generation != t.Generation || !source.Quiescent || source.FinishedAt == nil ||
		(source.State != "succeeded" && source.State != "failed" && source.State != "stopped") || !receiptMatchesTask(source, t, p) || source.Base != o.Base || source.Head != o.Head || !reflect.DeepEqual(source.DeliveryOutcome, o.Report) {
		return "delivery_outcome_evidence_mismatch", nil
	}
	var history domain.DeliveryOutcomeStatus
	if e := tx.Get("delivery_outcome_history", source.ID, &history); e != nil {
		if errors.Is(e, domain.ErrNotFound) {
			return "delivery_outcome_evidence_mismatch", nil
		}
		return "", e
	}
	derivedNoDiff := o.ContinuationState == "waiting_no_diff_evidence"
	if derivedNoDiff {
		var observation emptyDeliveryReceipt
		var candidate domain.Candidate
		if history.Holding || t.CurrentCandidateID == "" || o.Outcome != "needs_verification" || o.ArtifactState != "accepted" ||
			tx.Get("delivery_no_diff_hold", source.ID, &observation) != nil ||
			tx.Get("candidate", t.CurrentCandidateID, &candidate) != nil ||
			candidate.State != "accepted" || candidate.Commit != "" || candidate.Main != "" || candidate.Review != nil || candidate.CheckRunID != "" ||
			observation != (emptyDeliveryReceipt{CandidateID: candidate.ID, SourceRunID: source.ID, Base: o.OriginalBase, Head: o.Head, ArtifactID: o.ArtifactID, AuthorizationVersion: t.AuthorizationVersion, PolicyVersion: p.PolicyVersion}) ||
			candidate.SourceRunID != source.ID || candidate.Base != observation.Base || candidate.Head != observation.Head {
			return "delivery_outcome_evidence_mismatch", nil
		}
		m.Fence = append(m.Fence, observation, candidate)
	}
	m.Fence = append(m.Fence, source, history)
	if (!history.Holding && !derivedNoDiff) || history.Outcome != o.Outcome || history.SourceRunID != o.SourceRunID || history.OriginalNodeID != o.OriginalNodeID || history.ArtifactID != o.ArtifactID || history.ArtifactState != o.ArtifactState || history.Head != o.Head || history.Base != o.Base || history.OriginalBase != o.OriginalBase || history.FrozenMain != o.FrozenMain || !reflect.DeepEqual(history.Report, o.Report) {
		return "delivery_outcome_evidence_mismatch", nil
	}
	switch o.ArtifactState {
	case "accepted":
		var a domain.Artifact
		if e := tx.Get("artifact", o.ArtifactID, &a); e != nil {
			if errors.Is(e, domain.ErrNotFound) {
				return "delivery_outcome_material_missing", nil
			}
			return "", e
		}
		if !updateArtifactIdentityValid(a, source.ID) {
			return "delivery_outcome_material_missing", nil
		}
		m.Artifact = &a
		m.Fence = append(m.Fence, a)
		if o.FrozenMain != "" {
			if _, e := gitops.ParseOID(o.FrozenMain); e != nil || source.DeliveryMain != o.FrozenMain {
				return "delivery_outcome_evidence_mismatch", nil
			}
		}
		for _, oid := range []string{o.Head, o.Base, o.OriginalBase} {
			if _, e := gitops.ParseOID(oid); e != nil {
				return "delivery_outcome_evidence_mismatch", nil
			}
		}
	case "not_accepted":
		// Lack of an upload alone is not proof of a clean original workspace.
		if o.ArtifactID != "" || o.Head != source.Base || !((o.Report != nil && o.Report.ProcessState == "not_started") || (source.ScopePreservation != nil && source.ScopePreservation.State == "clean" && source.ScopePreservation.Base == source.Base)) {
			return "delivery_outcome_material_missing", nil
		}
	default:
		return "delivery_outcome_unsettled", nil
	}
	return "", nil
}
func (s *Service) updateArtifactPreserved(ctx context.Context, a domain.Artifact, runID string, verify bool) bool {
	if !updateArtifactIdentityValid(a, runID) {
		return false
	}
	path, e := safeBackupFile(s.Dir, filepath.ToSlash(filepath.Join("artifacts", a.ID)))
	if e != nil {
		return false
	}
	info, e := os.Stat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() != a.Size {
		return false
	}
	if verify {
		file, e := describeBackupFile(ctx, s.Dir, "artifacts/"+a.ID)
		if e != nil || file.SHA256 != a.SHA256 || file.Size != a.Size {
			return false
		}
	}
	return true
}

// All fields are read under a short DB view, then independently verified
// outside that view. Fence retains the exact authority and receipt inputs.
type updateMaterialCheck struct {
	Issue          domain.UpdateIssue
	Artifact       *domain.Artifact
	PriorArtifacts []domain.Artifact
	Commits        []string
	Fence          []any
}

func (s *Service) UpdateReadiness(ctx context.Context, phase string, preserve, verifyMaterial bool) domain.UpdateReadiness {
	return s.updateReadinessWithVerifier(ctx, phase, preserve, verifyMaterial, s.verifyUpdateMaterial)
}
func (s *Service) updateReadinessWithVerifier(ctx context.Context, phase string, preserve, verifyMaterial bool, verify func(context.Context, updateMaterialCheck, bool) bool) domain.UpdateReadiness {
	initial, checks := s.collectUpdateReadiness(ctx, phase, preserve)
	if !initial.Ready {
		initial.Notices = []domain.UpdateIssue{}
		return initial
	}
	if len(checks) == 0 {
		return initial
	}
	bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var failures []domain.UpdateIssue
	for _, m := range checks {
		if bounded.Err() != nil || !verify(bounded, m, verifyMaterial) {
			failures = append(failures, m.Issue)
		}
	}
	final, current := s.collectUpdateReadiness(ctx, phase, preserve)
	if !final.Ready {
		final.Notices = []domain.UpdateIssue{}
		return final
	}
	if !reflect.DeepEqual(checks, current) {
		final.Blockers = append(final.Blockers, updateIssue("readiness_changed", "system", "", "", "", "保全材料对应的候选、授权或回执在核对期间发生变化。", preserveImpact, "重新进行更新预检，不要继续旧核对结果。"))
	} else {
		final.Blockers = append(final.Blockers, failures...)
	}
	if bounded.Err() != nil && len(final.Blockers) == 0 {
		final.Blockers = append(final.Blockers, updateIssue("readiness_unavailable", "system", "", "", "", "保全材料核对未在限时内完成。", preserveImpact, "检查本机资源后重新预检。"))
	}
	final.Ready = len(final.Blockers) == 0
	if !final.Ready {
		final.Notices = []domain.UpdateIssue{}
	}
	return final
}
func (s *Service) verifyUpdateMaterial(ctx context.Context, m updateMaterialCheck, verify bool) bool {
	if m.Artifact != nil && !s.updateArtifactPreserved(ctx, *m.Artifact, m.Artifact.RunID, verify) {
		return false
	}
	for _, ar := range m.PriorArtifacts {
		if !s.updateArtifactPreserved(ctx, ar, ar.RunID, verify) {
			return false
		}
	}
	if verify {
		g := gitops.New("git")
		for _, oid := range m.Commits {
			if _, e := g.CommitTree(ctx, filepath.Join(s.Dir, "repository"), gitops.OID(oid)); e != nil {
				return false
			}
		}
	}
	return ctx.Err() == nil
}
func updateArtifactIdentityValid(a domain.Artifact, runID string) bool {
	_, e := hex.DecodeString(a.SHA256)
	return e == nil && a.RunID == runID && a.Size > 0 && a.Size <= 64<<20 && len(a.SHA256) == 64 && a.ID == runID+"_"+a.SHA256 && !strings.ContainsAny(a.ID, "/\\") && gitops.ValidatePath(a.ID) == nil
}
