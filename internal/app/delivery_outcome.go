package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/process"
	"coordica/internal/store"
)

func deliveryHoldCode(outcome string) string {
	switch outcome {
	case "blocked":
		return "delivery_blocked"
	case "partial":
		return "delivery_partial"
	default:
		return "delivery_verification"
	}
}
func deliveryHolding(t domain.Task) bool {
	return t.DeliveryOutcome != nil && t.DeliveryOutcome.Holding
}

// Never persist unrestricted model prose or unknown codes in outcome fields.
// Runner reports fixed stage/categories; server derives display descriptions.
func normalizeDeliveryReport(report *domain.DeliveryOutcomeReport, stopped bool) *domain.DeliveryOutcomeReport {
	if report == nil {
		return nil
	}
	v := &domain.DeliveryOutcomeReport{Outcome: report.Outcome, RemainingItems: []string{}, ContinuationConditions: []string{}}
	switch v.Outcome {
	case "delivered", "blocked", "partial", "needs_verification":
	default:
		v.Outcome = "needs_verification"
	}
	for _, item := range report.RemainingItems {
		switch item {
		case "implementation", "tests", "documentation", "acceptance", "environment", "dependency", "owner_decision":
			found := false
			for _, old := range v.RemainingItems {
				found = found || old == item
			}
			if !found {
				v.RemainingItems = append(v.RemainingItems, item)
			}
		default:
			// Unknown categories must not disappear into a delivered report.
			if v.Outcome == "delivered" {
				v.Outcome = "needs_verification"
			}
		}
	}
	switch report.DiagnosticCode {
	case "none", "incomplete", "environment", "dependency", "scope", "owner_decision", "unknown", "artifact_pending", "scope_required", "agent_blocked", "explicit_partial", "agent_report_missing", "workspace_unverified", "execution_stopped", "execution_failed", "document_pending", "review_pending", "workspace_timeout", "execution_preflight_failed", "agent_reported_delivered", "agent_uncertain", "execution_timeout", "stop_unconfirmed", "no_change", "environment_unready", "command_denied", "scope_violation", "review_blocked", "windows_execution_unready", "windows_sandbox_probe_failed", "windows_sandbox_read_failed", "windows_sandbox_write_failed", "windows_helper_canceled", "windows_helper_init_failed", "windows_command_not_started", "windows_approval_policy_mismatch":
		v.DiagnosticCode = report.DiagnosticCode
	default:
		v.DiagnosticCode = "unknown"
	}
	switch report.ProcessState {
	case "not_started", "stopped", "unknown":
		v.ProcessState = report.ProcessState
	default:
		v.ProcessState = "unknown"
	}
	if !stopped {
		v.ProcessState = "unknown"
	} else if v.ProcessState == "stopped" && report.ProcessExitCode != nil {
		code := *report.ProcessExitCode
		v.ProcessExitCode = &code
	}
	switch report.ArtifactState {
	case "not_applicable", "none", "local", "uploaded":
		v.ArtifactState = report.ArtifactState
	default:
		v.ArtifactState = "none"
	}
	if report.ChangedFiles != nil && *report.ChangedFiles >= 0 && *report.ChangedFiles <= 100000 {
		n := *report.ChangedFiles
		v.ChangedFiles = &n
	}
	switch report.LastSuccessfulStep {
	case "已收到执行授权", "Agent 进程已停止", "已保留原工作区", "已核对固定工作区", "已验证合规差异", "代码材料已上传":
		v.LastSuccessfulStep = report.LastSuccessfulStep
	}
	if v.ArtifactState == "uploaded" {
		v.LastSuccessfulStep = "已提交固定材料，等待 Center 核对"
	} else if v.LastSuccessfulStep != "" {
		// Known fixed vocabulary only.
	} else if v.ProcessState == "stopped" {
		v.LastSuccessfulStep = "原进程已返回"
	} else if v.ProcessState == "not_started" {
		v.LastSuccessfulStep = "尚未启动 Agent"
	} else {
		v.LastSuccessfulStep = "执行状态待核对"
	}
	v.ContinuationConditions = []string{"确认原执行停止", "核对原主机工作区及执行预检", "核对固定材料和授权"}
	switch v.DiagnosticCode {
	case "environment", "workspace_unverified", "workspace_timeout", "execution_preflight_failed", "execution_timeout", "environment_unready", "command_denied", "windows_execution_unready", "windows_sandbox_probe_failed", "windows_sandbox_read_failed", "windows_sandbox_write_failed":
		v.Diagnosis = "工作区或执行环境尚未证实可用"
	case "windows_helper_canceled":
		v.Diagnosis = "Windows 正式执行辅助程序启动被取消；请原机进行正式诊断。基础隔离预检不代表正式执行可用。"
	case "windows_helper_init_failed":
		v.Diagnosis = "Windows 正式执行辅助程序初始化失败；请原机核对当前代理和沙箱配置后正式诊断。"
	case "windows_command_not_started":
		v.Diagnosis = "Windows 内部命令返回负退出状态，未证实命令已执行；外层成功不能代表业务交付。"
	case "windows_approval_policy_mismatch":
		v.Diagnosis = "生效审批策略与预期 never 不符；请原机核对正式执行配置。"
	case "dependency":
		v.Diagnosis = "依赖条件未满足"
	case "scope", "scope_required", "scope_violation":
		v.Diagnosis = "任务授权范围待核对"
	case "owner_decision":
		v.Diagnosis = "存在明确需 Owner 核对的事项"
	case "stop_unconfirmed":
		v.Diagnosis = "原执行树尚未确认停止"
	case "no_change":
		v.Diagnosis = "未核验到真实工作区差异"
	case "agent_reported_delivered":
		v.Diagnosis = "Agent 声明已交付；仍需固定候选的独立证据"
	default:
		v.Diagnosis = "业务成果与执行证据仍待核对"
	}
	return v
}

// Called only for the authenticated owning implementation Run, after stop and
// accounting have been set. Store exact artifact receipt, never infer accepted
// from Runner string. A missing v1 report may not enter candidate preparation.
// A legacy accepted workflow remains compatible but status is needs_verification.
func recordDeliveryOutcome(tx *store.Tx, t *domain.Task, r *domain.Run, req domain.CompleteRequest, valid bool) (bool, error) {
	if r.Kind != "implement" {
		return false, nil
	}
	if r.DeliveryOutcomeVersion == 0 && req.DeliveryOutcome == nil && !(valid && req.Status == "succeeded") {
		return false, nil
	}
	v := normalizeDeliveryReport(req.DeliveryOutcome, req.Quiescent)
	r.DeliveryOutcome = v
	if req.IntentStatus == "scope_requested" || t.ScopeContinuation != nil && req.Status == "stopped" {
		if t.DeliveryOutcome != nil && t.DeliveryOutcome.ContinuationState == "claimed" {
			t.DeliveryOutcome.Holding = true
			t.DeliveryOutcome.ResumeAuthorized = false
			t.DeliveryOutcome.ContinuationState = "waiting_stop_evidence"
			t.DeliveryOutcome.Reason = "原机续作请求扩围；保留固定材料和范围回执，须联合核对后继续"
		}
		return false, nil
	}
	out := domain.DeliveryOutcomeStatus{Outcome: "needs_verification", SourceRunID: r.ID, OriginalNodeID: r.NodeID, Base: r.Base, OriginalBase: r.Base, FrozenMain: r.DeliveryMain, ArtifactState: "unknown", Report: v, NeedsOwnerVerification: true}
	if r.DeliveryBase != "" {
		out.OriginalBase = r.DeliveryBase
	}
	if req.ArtifactID != "" {
		var ar domain.Artifact
		err := tx.Get("artifact", req.ArtifactID, &ar)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return false, err
		}
		if err == nil && ar.RunID == r.ID {
			if _, parseErr := gitops.ParseOID(req.Head); parseErr == nil {
				out.ArtifactID, out.Head, out.ArtifactState = ar.ID, req.Head, "accepted"
			}
		}
	}
	if out.ArtifactState != "accepted" && req.Quiescent {
		out.ArtifactState = "not_accepted"
	}
	// An acknowledged unknown-stop receipt may already have bound a
	// material. A later bare stop observation proves only quiescence, not
	// that no more work occurred after the earlier snapshot. Preserve its
	// provenance and keep it blocked rather than overwriting the receipt or
	// silently authorizing an older worktree as the final stopped result.
	priorUnverifiedMaterial := false
	if r.DeliveryOutcomeVersion == domain.DeliveryOutcomeContractVersion && req.Status == "stopped" && req.Quiescent && req.ArtifactID == "" && out.ArtifactState != "accepted" {
		var prior domain.DeliveryOutcomeStatus
		if err := tx.Get("delivery_outcome_history", r.ID, &prior); err == nil {
			if prior.Holding && prior.SourceRunID == r.ID && prior.OriginalNodeID == r.NodeID && prior.Base == r.Base && prior.OriginalBase == out.OriginalBase &&
				prior.ArtifactState == "accepted" && prior.ArtifactID != "" && prior.Head != "" && prior.Head == r.Head && (prior.Report == nil || prior.Report.ProcessState == "unknown") {
				var artifact domain.Artifact
				if err = tx.Get("artifact", prior.ArtifactID, &artifact); err != nil && !errors.Is(err, domain.ErrNotFound) {
					return false, err
				}
				if err == nil && artifact.RunID == r.ID {
					out.ArtifactID, out.ArtifactState, out.Head = prior.ArtifactID, prior.ArtifactState, prior.Head
					priorUnverifiedMaterial = true
				}
			}
		} else if !errors.Is(err, domain.ErrNotFound) {
			return false, err
		}
	}
	if v != nil && (v.Outcome == "blocked" || v.Outcome == "partial") {
		out.Outcome = v.Outcome
	}
	// A reported delivered outcome is only a declaration: ordinary fixed
	// candidate preparation, independent review, and registered checks follow.
	reported := v != nil && v.Outcome == "delivered" && len(req.DeliveryOutcome.RemainingItems) == 0 && len(v.RemainingItems) == 0 && v.ChangedFiles != nil && *v.ChangedFiles > 0 && v.ProcessState == "stopped" && (v.ProcessExitCode == nil || *v.ProcessExitCode == 0) && (v.DiagnosticCode == "agent_reported_delivered" || v.DiagnosticCode == "none")
	legacy := r.DeliveryOutcomeVersion == 0 && v == nil
	allow := valid && req.Status == "succeeded" && (legacy || reported && out.ArtifactState == "accepted")
	// Never mask a stronger existing pause, scope, authorization or budget hold.
	if !allow {
		out.Holding = true
		out.ContinuationState = "waiting"
		out.Reason = "原业务成果未完成或未核实；固定材料保留，不自动恢复、换机或消耗返修额度"
		if priorUnverifiedMaterial {
			out.ContinuationState = "waiting_stop_evidence"
			out.Reason = "此前已保存原快照；本次仅确认停止，尚未核对停止后的最终工作区，不能自动接续"
		}
		// A positive pre-launch or clean scope stop can prove the original issued
		// base is all that exists. Lack of data/timeouts alone cannot prove clean.
		if out.Head == "" && r.Quiescent && ((v != nil && v.ProcessState == "not_started") || (r.ScopePreservation != nil && r.ScopePreservation.State == "clean" && r.ScopePreservation.Base == r.Base)) {
			out.Head = r.Base
		}
	} else {
		out.Reason = "进程已交回材料；业务结果等待固定候选验证和独立评审"
	}
	if out.Head != "" {
		r.Head = out.Head
	}
	if err := tx.Put("delivery_outcome_history", r.ID, out); err != nil {
		return false, err
	}
	if t.State != "cancelled" && t.State != "integrated" {
		t.DeliveryOutcome = &out
		if out.Holding {
			if t.DevelopmentNodeID == "" && t.WorkShareID == "" {
				t.DevelopmentNodeID = r.NodeID
			}

			if t.HoldReason == "" || t.HoldReason == "offline" {
				t.HoldReason = deliveryHoldCode(out.Outcome)
			}
			if r.Quiescent {
				t.CurrentRunID = ""
				if t.CurrentCandidateID == "" {
					t.State = "ready"
				}
			}
		}
	}
	return out.Holding, nil
}

// Same DB view is used for display and Owner confirmation. No new grant or
// automatic replay; an absent or malformed material receipt remains blocked.
func deliveryResumeGate(tx *store.Tx, p domain.Project, t domain.Task, now time.Time) (domain.Run, error) {
	return deliverySourceGate(tx, p, t, now, false)
}

func deliverySourceGate(tx *store.Tx, p domain.Project, t domain.Task, now time.Time, verification bool) (domain.Run, error) {
	var r domain.Run
	o := t.DeliveryOutcome
	deny := func(msg string) (domain.Run, error) { return r, domain.Fail("conflict", msg) }
	if o != nil && o.ContinuationState == "waiting_stop_evidence" {
		return deny("保留原快照，但未核对停止后的最终工作区；不能使用旧材料自动接续")
	}
	if o == nil || !o.Holding || o.ResumeAuthorized || o.ContinuationState == "claimed" || o.Head == "" {
		return deny("尚无可核对的原固定快照或接续已授权")
	}
	if p.Paused || domain.TaskFinished(t) || t.ApprovedVersion == 0 || t.CurrentRunID != "" || t.ReservedSeconds != 0 || t.CurrentCandidateID != "" || t.ScopeContinuation != nil || t.CodexPilotNodeID != "" {
		return deny("项目暂停、执行仍在途或存在其他候选/续作授权；保留原成果")
	}
	if t.HoldReason != "" && t.HoldReason != "paused" && t.HoldReason != "delivery_blocked" && t.HoldReason != "delivery_partial" && t.HoldReason != "delivery_verification" {
		return deny("先解决现有更强的调度门禁")
	}
	if err := tx.Get("run", o.SourceRunID, &r); err != nil {
		return r, err
	}
	if r.TaskID != t.ID || r.Kind != "implement" || r.NodeID != o.OriginalNodeID || !r.Quiescent || active(r) || r.State == "lost" || r.Generation != t.Generation || r.AuthorizationVersion != t.AuthorizationVersion || r.PolicyVersion != p.PolicyVersion || r.BaselineVersion != t.BaselineVersion || r.BaselineDigest != t.BaselineDigest || r.GoalVersion != t.GoalVersion || r.GoalAuthorizationVersion != t.GoalAuthorizationVersion || !maps.Equal(r.RequirementRevisions, t.RequirementRevisions) || r.Base != o.Base || r.Head != o.Head {
		return deny("原执行停止、授权、主机、目标或固定材料已变化")
	}
	var history domain.DeliveryOutcomeStatus
	if err := tx.Get("delivery_outcome_history", r.ID, &history); err != nil {
		return deny("缺少原交付回执")
	}
	if !history.Holding || history.Outcome != o.Outcome || history.SourceRunID != o.SourceRunID || history.OriginalNodeID != o.OriginalNodeID ||
		history.ArtifactID != o.ArtifactID || history.ArtifactState != o.ArtifactState || history.Base != o.Base || history.Head != o.Head || history.OriginalBase != o.OriginalBase || history.FrozenMain != o.FrozenMain || !reflect.DeepEqual(history.Report, o.Report) {
		return deny("原交付回执已变化")
	}
	if _, ok := deliveryFrozenMain(tx, r, *o); !ok {
		return deny("原工作输入、候选来源或冻结主干证据不一致")
	}
	if err := requireQuiescence(tx, t.ID); err != nil {
		return r, err
	}
	if err := baselineGate(tx, &t, false); err != nil {
		return r, err
	}
	if err := goalAuthority(tx, &t, false); err != nil {
		return r, err
	}
	if !verification && taskTimeExhausted(tx, t) {
		return deny("原任务有限预算不足，不能隐式增加")
	}
	if o.ArtifactState == "accepted" {
		var ar domain.Artifact
		if err := tx.Get("artifact", o.ArtifactID, &ar); err != nil {
			return r, err
		}
		if !updateArtifactIdentityValid(ar, r.ID) {
			return deny("快照不属于原执行或材料标识不一致")
		}
	} else if o.Head != r.Base || !((o.Report != nil && o.Report.ProcessState == "not_started") || (r.ScopePreservation != nil && r.ScopePreservation.State == "clean" && r.ScopePreservation.Base == r.Base)) {
		return deny("缺少原快照或已知空工作区证明；禁止从主线重新开发")
	}
	var n domain.Node
	if err := tx.Get("node", r.NodeID, &n); err != nil {
		return r, err
	}
	dev, err := developmentNode(tx, t)
	if err != nil {
		return r, err
	}
	if dev != "" && dev != r.NodeID {
		return deny("原主责节点已变化；禁止隐式换机")
	}
	if verification {
		if o.ArtifactState != "accepted" {
			return deny("只有已签收固定材料可单独验证")
		}
		return r, nil
	}
	if err := goalGate(tx, &t, false); err != nil {
		return r, err
	}
	if err := heldVerificationIdle(tx, t.ID); err != nil {
		return r, err
	}
	settings, err := automation(tx)
	if err != nil {
		return r, err
	}
	_, _, ok := taskExecution(n, t.Tool, settings)
	if n.Revoked || n.DisabledNewWork || n.Draining || n.LastSeen.IsZero() || now.Sub(n.LastSeen) < 0 || now.Sub(n.LastSeen) > 30*time.Second || !ok || !nodeAllows(n, t.Tool, "implement") || !available(n.Capabilities, t.Tool) || !executionPreflightReady(n, t.Tool, "implement") || !nodeDeliveryEligible(p, n) {
		return deny("原主机尚未恢复、不可用或预检未通过")
	}
	return r, nil
}

func deliveryOutcomePresentation(tx *store.Tx, p domain.Project, t *domain.Task, now time.Time) error {
	if t.DeliveryOutcome == nil {
		return nil
	}
	o := *t.DeliveryOutcome
	t.DeliveryOutcome = &o
	o.CanResume = false
	o.CanVerify = false
	if !o.Holding || o.ResumeAuthorized {
		return nil
	}
	if r, err := deliverySourceGate(tx, p, *t, now, true); err == nil && heldVerificationIdle(tx, t.ID) == nil {
		o.CanVerify = true
		frozen, _ := deliveryFrozenMain(tx, r, o)
		defer func() { o.FrozenMain = frozen }()
	}
	// The durable receipt still has its original fields; deriving FrozenMain
	// above must not feed a modified projection into the local gate.
	r, err := deliveryResumeGate(tx, p, *t, now)
	if err == nil {
		o.FrozenMain, _ = deliveryFrozenMain(tx, r, o)
		o.CanResume = true
		return nil
	}
	var problem *domain.Error
	if errors.As(err, &problem) || errors.Is(err, domain.ErrNotFound) {
		o.Reason = err.Error()
		return nil
	}
	return err
}

func (w *Integrator) ResumeDelivery(ctx context.Context, a Actor, key, id string, in domain.DeliveryResumeRequest) (json.RawMessage, error) {
	return w.prepareDeliveryResume(ctx, a, key, id, in, false, false)
}

// Preview uses exactly the same source, fresh-main, scope, and material checks
// as confirmation. It neither creates a Run nor grants continuation.
func (w *Integrator) PreviewDeliveryResume(ctx context.Context, a Actor, id string, in domain.DeliveryResumeRequest) (json.RawMessage, error) {
	return w.prepareDeliveryResume(ctx, a, "", id, in, true, false)
}
func (w *Integrator) prepareDeliveryResume(ctx context.Context, a Actor, key, id string, in domain.DeliveryResumeRequest, preview, verification bool) (json.RawMessage, error) {
	return w.prepareDeliveryResumeMode(ctx, a, key, id, in, preview, verification, false)
}

// Automatic mode is internal only; the HTTP-facing wrapper always uses the
// authenticated Owner. The exact immutable material checks are shared.
func (w *Integrator) prepareDeliveryResumeMode(ctx context.Context, a Actor, key, id string, in domain.DeliveryResumeRequest, preview, verification, automatic bool) (json.RawMessage, error) {
	if automatic {
		if a.ID != "center" || a.Role != "system" || preview || verification {
			return nil, domain.Fail("forbidden", "仅中心调度可执行已授权的自动接续")
		}
	} else if err := owner(a); err != nil {
		return nil, err
	}
	if (!preview && !reasonValid(in.Reason)) || in.SourceRunID == "" || in.ExpectedHead == "" {
		return nil, domain.Fail("invalid_input", "需要当前任务版本、原执行及固定提交")
	}
	action := "task.delivery_resume." + id
	if !preview {
		if raw, found, err := replayMutation(ctx, w.Service, a, key, action, in, nil); err != nil || found {
			return raw, err
		}
	}
	if !w.publicationMu.TryLock() {
		if automatic {
			return nil, domain.Fail("automatic_resume_busy", "中心正在核对候选，稍后重试")
		}
		return nil, domain.Fail("conflict", "中心正在核对候选，稍后重试")
	}
	defer w.publicationMu.Unlock()
	var t domain.Task
	var r domain.Run
	var p domain.Project
	var ar domain.Artifact
	var original string
	check := func(tx *store.Tx) error {
		if err := tx.Get("task", id, &t); err != nil {
			return err
		}
		if err := version(t.Version, in.ExpectedVersion); err != nil {
			return err
		}
		if t.DeliveryOutcome == nil || t.DeliveryOutcome.SourceRunID != in.SourceRunID || t.DeliveryOutcome.Head != in.ExpectedHead {
			return domain.Fail("conflict", "原快照或任务版本已变化")
		}
		var err error
		if p, err = getProject(tx); err != nil {
			return err
		}
		if r, err = deliverySourceGate(tx, p, t, w.Service.Now(), verification); err != nil {
			return err
		}
		if automatic {
			if err = automaticHeldDeliveryGate(tx, p, t, r, w.Service.Now()); err != nil {
				return err
			}
		}
		var ok bool
		if original, ok = deliveryFrozenMain(tx, r, *t.DeliveryOutcome); !ok {
			return domain.Fail("candidate_changed", "原候选和冻结主干证据不一致")
		}
		ar = domain.Artifact{}
		if t.DeliveryOutcome.ArtifactState == "accepted" {
			if err = tx.Get("artifact", t.DeliveryOutcome.ArtifactID, &ar); err != nil {
				return err
			}
		}
		return nil
	}
	if err := w.Service.DB.View(ctx, check); err != nil {
		return nil, err
	}
	main := original
	var err error
	// A fixed independent test never grants development or publishing:
	// its evidence is about the old snapshot, even if Git network is down.
	if !verification {
		main, err = w.repositoryBase(ctx, "delivery_resume", !automatic)
		if err != nil {
			if automatic && errors.Is(err, process.ErrTreeNotStopped) {
				return nil, domain.Fail("conflict", "Git 进程停止待核对，保留原快照")
			}
			return nil, domain.Fail("repository_unavailable", "无法读取当前主干；保留原快照，恢复 Git 后重试")
		}
		if main != original {
			return nil, domain.Fail("candidate_changed", "当前主干与冻结主干不同；保留原快照，需要重新确认")
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if verification {
		if err = w.Git.RequireCommit(ctx, w.repo(), gitops.OID(original)); err != nil {
			return nil, domain.Fail("candidate_changed", "缺少已冻结的本地主干材料，保留原包")
		}
	}
	if ar.ID != "" {
		m, err := w.Git.ImportBundle(ctx, w.repo(), filepath.Join(w.Service.Dir, "artifacts", ar.ID), gitops.OID(r.Base), gitops.OID(in.ExpectedHead))
		if err != nil || m.SHA256 != ar.SHA256 || m.Bytes != ar.Size {
			return nil, domain.Fail("candidate_changed", "原快照内容摘要或材料验证失败")
		}
	}
	scope, err := gitops.NewScope(t.AllowedPaths, p.ProtectedPaths)
	if err != nil {
		return nil, err
	}
	if _, err = w.Git.CheckScope(ctx, w.repo(), gitops.OID(original), gitops.OID(in.ExpectedHead), scope); err != nil {
		return nil, domain.Fail("scope", "原快照越出当前授权，不启动 Agent")
	}
	var goal *gitops.Scope
	if err = w.Service.DB.View(ctx, func(tx *store.Tx) error { var e error; goal, e = currentGoalScope(tx); return e }); err != nil {
		return nil, err
	}
	if goal != nil {
		if _, err = w.Git.CheckScope(ctx, w.repo(), gitops.OID(original), gitops.OID(in.ExpectedHead), goal); err != nil {
			return nil, err
		}
	}
	dir, err := os.MkdirTemp(w.Service.Dir, "delivery-resume-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	bundle, work := filepath.Join(dir, "input.bundle"), filepath.Join(dir, "work")
	if _, err = w.Git.CreateSnapshotBundle(ctx, w.repo(), gitops.OID(in.ExpectedHead), bundle); err != nil {
		return nil, err
	}
	if err = w.Git.CloneSnapshot(ctx, bundle, gitops.OID(in.ExpectedHead), work); err != nil {
		return nil, err
	}
	digest, err := w.Git.MaterializedDigest(ctx, work, gitops.OID(in.ExpectedHead))
	if err != nil {
		return nil, err
	}
	if preview {
		if err = w.Service.DB.View(ctx, check); err != nil {
			return nil, err
		}
		if original != main {
			return nil, domain.Fail("candidate_changed", "原基线已变化")
		}
		return json.Marshal(domain.DeliveryResumePreview{TaskVersion: t.Version, SourceRunID: r.ID, OriginalNodeID: r.NodeID, FrozenMain: main, WorkInput: r.Base, Head: in.ExpectedHead, MaterializedDigest: digest})
	}
	return w.Service.mutate(ctx, a, key, action, in, func(tx *store.Tx) (any, error) {
		if err := check(tx); err != nil {
			return nil, err
		}
		if original != main {
			return nil, domain.Fail("candidate_changed", "原基线已变化")
		}
		if automatic {
			// Consume exactly one bounded automatic continuation for the
			// existing approval in the same transaction as the grant.
			if err := tx.Put("automatic_delivery_resume", t.ID, automaticDeliveryResumeRecord{AuthorizationVersion: t.AuthorizationVersion, SourceRunID: r.ID, Granted: true}); err != nil {
				return nil, err
			}
		}
		t.DeliveryOutcome.ResumeAuthorized = true
		t.DeliveryOutcome.ResumeMain = main
		t.DeliveryOutcome.ResumeDigest = digest
		t.DeliveryOutcome.ContinuationState = "ready"
		t.DeliveryOutcome.CanResume = false
		if automatic {
			t.DeliveryOutcome.Reason = "原节点能力已复检；固定材料与当前主干已核验，等待原机一次性接续"
		}
		if t.DevelopmentNodeID == "" {
			t.DevelopmentNodeID = r.NodeID
		}
		t.State = "ready"
		t.HoldReason = ""
		t.Version++
		if err := tx.Put("task", t.ID, t); err != nil {
			return nil, err
		}
		kind := "task.delivery_resume"
		if automatic {
			kind = "task.automatic_delivery_resume"
		}
		return t, w.Service.audit(tx, a, kind, t.ID, r.ID+"; original_node="+r.NodeID+"; "+strings.TrimSpace(in.Reason))
	})
}

// claimDeliveryContinuation is an exact one-use fence. Check the durable
// original source again inside the claim transaction; original node only.
func claimDeliveryContinuation(tx *store.Tx, p domain.Project, t domain.Task, n domain.Node, req domain.ClaimRequest, base string, now time.Time) (bool, error) {
	if !deliveryHolding(t) {
		return false, nil
	}
	o := t.DeliveryOutcome
	if !o.ResumeAuthorized || o.ContinuationState != "ready" || o.ResumeMain != base || o.ResumeDigest == "" || o.OriginalNodeID != n.ID || req.DeliveryOutcomeVersion != domain.DeliveryOutcomeContractVersion || req.FixedHandoffVersion != domain.FixedHandoffVersion {
		return false, nil
	}
	// Ignore the already-issued continuation bit only to run current source
	// checks. Keep the actual stored value until claim consumes it atomically.
	copy := *o
	copy.ResumeAuthorized = false
	copy.ContinuationState = "waiting"
	t.DeliveryOutcome = &copy
	r, err := deliveryResumeGate(tx, p, t, now)
	if err != nil {
		if isContinuousDomainError(err) || errors.Is(err, domain.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	frozen, ok := deliveryFrozenMain(tx, r, copy)
	if !ok || frozen != base {
		return false, nil
	}
	return true, nil
}

func revokeUnusedDeliveryResume(t *domain.Task) {
	if t.DeliveryOutcome == nil || !t.DeliveryOutcome.ResumeAuthorized {
		return
	}
	t.DeliveryOutcome.ResumeAuthorized = false
	t.DeliveryOutcome.ContinuationState = "waiting"
	t.DeliveryOutcome.ResumeDigest = ""
	t.DeliveryOutcome.ResumeMain = ""
	t.HoldReason = deliveryHoldCode(t.DeliveryOutcome.Outcome)
}

// Business delivery is not a successful process or even an accepted bundle.
// Re-read the current fixed candidate's actual registered checks and review
// receipt, with the original authority, before marking any new delivery verified.
func deliveryEvidence(tx *store.Tx, t domain.Task, p domain.Project, c domain.Candidate) (bool, bool, error) {
	var source domain.Run
	if err := tx.Get("run", c.SourceRunID, &source); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return false, false, nil
		}
		return false, false, err
	}
	required := source.DeliveryOutcomeVersion == domain.DeliveryOutcomeContractVersion
	if !finishedReviewEvidence(source) || source.Kind != "implement" || !receiptMatchesTask(source, t, p) || source.Head != c.Head || t.CurrentCandidateID != c.ID || c.CheckPlan == nil || c.CheckPlan.PolicyVersion != p.TestPolicyVersion || c.CheckRunID == "" || c.Review == nil || c.Review.Verdict != "approve" || c.Review.Candidate != c.Commit {
		return required, false, nil
	}
	if required && (source.DeliveryOutcome == nil || source.DeliveryOutcome.Outcome != "delivered") {
		return required, false, nil
	}
	if t.ArtifactType != "document" && len(c.CheckPlan.Checks) == 0 {
		return required, false, nil
	}
	var check, review domain.Run
	if err := tx.Get("run", c.CheckRunID, &check); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return required, false, nil
		}
		return required, false, err
	}
	if err := tx.Get("run", c.Review.RunID, &review); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return required, false, nil
		}
		return required, false, err
	}
	if !finishedReviewEvidence(check) || !receiptMatchesTask(check, t, p) || check.Kind != "validation" || check.CandidateID != c.ID || check.Base != c.Commit || check.CheckPlanDigest != c.CheckPlan.Digest || !domain.ChecksPassed(c.CheckPlan.Checks, check.CheckResults) || !(len(check.CheckResults) == 0 && len(c.Checks) == 0 || reflect.DeepEqual(check.CheckResults, c.Checks)) || !finishedReviewEvidence(review) || !receiptMatchesTask(review, t, p) || review.Kind != "review" || review.Base != c.Commit || review.CandidateID != c.ID {
		return required, false, nil
	}
	var receipt domain.Review
	if err := tx.Get("review_receipt", review.ID, &receipt); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return required, false, nil
		}
		return required, false, err
	}
	if !reflect.DeepEqual(receipt, *c.Review) {
		return required, false, nil
	}
	return required, true, nil
}
func refreshDeliveryVerification(tx *store.Tx, p domain.Project, t *domain.Task, c domain.Candidate) error {
	if t.DeliveryOutcome == nil || t.DeliveryOutcome.SourceRunID != c.SourceRunID {
		return nil
	}
	o := t.DeliveryOutcome
	required, verified, err := deliveryEvidence(tx, *t, p, c)
	if err != nil {
		return err
	}
	if verified {
		o.Outcome = "delivered"
		o.NeedsOwnerVerification = false
		o.Holding = false
		o.Reason = "已核验当前固定候选的独立检查及审查回执；不等于需求验收或已合并"
	} else {
		o.Outcome = "needs_verification"
		o.NeedsOwnerVerification = true
		o.Reason = "固定候选仍缺有效的独立检查或审查回执；不能认定业务交付"
		if required && (c.State == "ready_to_land" || c.State == "review_only") && t.HoldReason == "" {
			t.HoldReason = "delivery_verification"
		}
	}
	return nil
}

// A derived no-diff observation is separate from the original immutable
// execution receipt. It binds the material inspected by Center, allowing
// maintenance to preserve a stationary result without claiming it is delivered.
type emptyDeliveryReceipt struct {
	CandidateID          string
	SourceRunID          string
	Base                 string
	Head                 string
	ArtifactID           string
	AuthorizationVersion int64
	PolicyVersion        int64
}

// A report claiming changes does not create validation or review work when
// the actual scope-checked bundle has no changed path. Retain the material.
func (w *Integrator) holdEmptyDelivery(ctx context.Context, c domain.Candidate) error {
	return w.Service.DB.Update(ctx, func(tx *store.Tx) error {
		var current domain.Candidate
		if err := tx.Get("candidate", c.ID, &current); err != nil {
			return err
		}
		var t domain.Task
		if err := tx.Get("task", c.TaskID, &t); err != nil {
			return err
		}
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		if current.State != "accepted" || current.Version != c.Version || current.Head != c.Head || t.CurrentCandidateID != c.ID || !candidateAuthority(tx, t, p, current) {
			return nil
		}
		if t.DeliveryOutcome == nil || t.DeliveryOutcome.SourceRunID != c.SourceRunID {
			return domain.Fail("conflict", "原业务报告不匹配")
		}
		t.DeliveryOutcome.Outcome = "needs_verification"
		t.DeliveryOutcome.NeedsOwnerVerification = true
		t.DeliveryOutcome.Holding = true
		t.DeliveryOutcome.ContinuationState = "waiting_no_diff_evidence"
		t.DeliveryOutcome.Reason = "实际授权范围内未核验到真实差异；保留原材料，不发起验证或审查"
		if err = tx.Put("delivery_no_diff_hold", c.SourceRunID, emptyDeliveryReceipt{
			CandidateID: c.ID, SourceRunID: c.SourceRunID, Base: c.Base, Head: c.Head,
			ArtifactID: t.DeliveryOutcome.ArtifactID, AuthorizationVersion: c.AuthorizationVersion, PolicyVersion: c.PolicyVersion,
		}); err != nil {
			return err
		}
		t.HoldReason = "delivery_verification"
		t.Version++
		if err = tx.Put("task", t.ID, t); err != nil {
			return err
		}
		return w.Service.audit(tx, Actor{ID: "center"}, "task.delivery_unverified", t.ID, "no actual scoped diff")
	})
}
