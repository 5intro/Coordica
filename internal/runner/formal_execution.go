package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"coordica/internal/agent"
	"coordica/internal/domain"
	"coordica/internal/process"
)

type formalExecutionHold struct {
	RunID  string    `json:"run_id,omitempty"`
	Code   string    `json:"code"`
	Model  string    `json:"model"`
	Effort string    `json:"effort"`
	At     time.Time `json:"at"`
}

type formalDiagnosticRequest struct {
	ctx                 context.Context
	role, model, effort string
	result              chan formalDiagnosticResult
}
type formalDiagnosticState struct {
	mu        sync.RWMutex
	holdMu    sync.Mutex
	historyMu sync.Mutex
	view      agent.FormalDiagnosticView
	workers   sync.WaitGroup
}

func (r *Runner) FormalDiagnosticStatus() agent.FormalDiagnosticView {
	r.formalState.mu.RLock()
	defer r.formalState.mu.RUnlock()
	v := r.formalState.view
	if v.State == "" {
		v.State = "idle"
	}
	return v
}
func (r *Runner) publishFormalDiagnostic(v agent.FormalDiagnosticView) {
	r.formalState.mu.Lock()
	defer r.formalState.mu.Unlock()
	r.formalState.view = v
}

type formalDiagnosticResult struct {
	Report agent.FormalExecutionReport
	Err    error
}

func formalFailureCode(code string) bool {
	switch code {
	case "windows_helper_timeout", "windows_helper_canceled", "windows_helper_init_failed", "windows_command_not_started", "windows_approval_policy_mismatch":
		return true
	}
	return false
}

func (r *Runner) formalHoldPath(role string) string {
	if role != "implement" && role != "review" {
		return ""
	}
	return filepath.Join(r.config.DataDir, "formal-execution-"+role+".json")
}

func (r *Runner) formalHold(role string) (formalExecutionHold, bool) {
	var hold formalExecutionHold
	path := r.formalHoldPath(role)
	if path == "" {
		return hold, false
	}
	err := readJSON(path, &hold)
	if errors.Is(err, os.ErrNotExist) {
		return hold, false
	}
	if err != nil || !formalFailureCode(hold.Code) {
		return formalExecutionHold{Code: "windows_command_not_started"}, true
	}
	return hold, true
}

func (r *Runner) rememberFormalFailure(run domain.Run, err error, result ...agent.Result) error {
	code := agent.ExecutionFailureCode(err)
	if !r.windowsPreflight || run.Tool != "codex" || !formalFailureCode(code) || r.formalHoldPath(run.Kind) == "" {
		return nil
	}
	// Keep the refusal across restart and basic preflight successes. A
	// later explicit formal diagnostic is the only automatic clear path.
	r.formalState.holdMu.Lock()
	defer r.formalState.holdMu.Unlock()
	prior, held := r.formalHold(run.Kind)
	next := formalExecutionHold{RunID: run.ID, Code: code, Model: run.Model, Effort: run.ReasoningEffort, At: time.Now().UTC()}
	if err := writePrivateJSON(r.formalHoldPath(run.Kind), retainStrongestFormalHold(prior, held, next)); err != nil {
		return errors.New("formal execution failure could not be durably recorded")
	}
	r.recordTaskFormalFailure(run, code, result)
	r.formalRuntimeDirty.Store(true)
	return nil
}

func (r *Runner) RequestFormalDiagnostic(ctx context.Context, role, model, effort string) (agent.FormalExecutionReport, error) {
	if !r.windowsPreflight || r.formalHoldPath(role) == "" || r.formalRequests == nil {
		return agent.FormalExecutionReport{}, domain.Fail("invalid_input", "仅 Windows 本机 Codex 开发或审查支持正式诊断")
	}
	req := formalDiagnosticRequest{ctx: ctx, role: role, model: model, effort: effort, result: make(chan formalDiagnosticResult, 1)}
	select {
	case <-ctx.Done():
		return agent.FormalExecutionReport{}, ctx.Err()
	case r.formalRequests <- req:
	}
	out := <-req.result
	return out.Report, out.Err
}

// Called by the serial admission loop, never while a claimed task, native
// probe, pending receipt or update is active. A diagnostic is not a Run.
func (r *Runner) decideFormalDiagnostic(parentCtx context.Context, req formalDiagnosticRequest) {
	respond := func(report agent.FormalExecutionReport, err error) {
		req.result <- formalDiagnosticResult{Report: report, Err: err}
	}
	if req.ctx.Err() != nil {
		respond(agent.FormalExecutionReport{}, req.ctx.Err())
		return
	}
	if err := r.maintenanceReady(); err != nil {
		respond(agent.FormalExecutionReport{}, domain.Fail("conflict", "本机执行或回执尚未静止，请空闲后重新检测"))
		return
	}
	var recoveryRunID string
	if hold, ok := r.formalHold(req.role); ok {
		if req.model != "" && req.model != hold.Model || req.effort != "" && req.effort != hold.Effort {
			respond(agent.FormalExecutionReport{}, domain.Fail("conflict", "请沿用失败执行的原模型与推理强度"))
			return
		}
		req.model, req.effort = hold.Model, hold.Effort
		recoveryRunID = hold.RunID
	}
	r.formalRunning.Store(true)
	r.publishFormalDiagnostic(agent.FormalDiagnosticView{State: "running", Role: req.role})
	r.formalState.workers.Add(1)
	respond(agent.FormalExecutionReport{}, nil)
	go func() {
		defer r.formalState.workers.Done()
		defer r.formalRunning.Store(false)
		probeCtx, cancel := context.WithTimeout(parentCtx, 90*time.Second)
		defer cancel()
		req.ctx = probeCtx
		r.runFormalDiagnostic(req, func(report agent.FormalExecutionReport, err error) {
			if err != nil || !report.Ready {
				if historyErr := r.recordFormalDiagnostic(req.role, recoveryRunID, report, err); historyErr != nil && err == nil {
					err = historyErr
				}
			}
			view := agent.FormalDiagnosticView{State: "complete", Role: req.role, Report: report}
			if err != nil {
				view.Code = "diagnostic_unavailable"
			}
			r.publishFormalDiagnostic(view)
			r.formalRuntimeDirty.Store(true)
		})
	}()
}
func (r *Runner) runFormalDiagnostic(req formalDiagnosticRequest, respond func(agent.FormalExecutionReport, error)) {
	prior, priorHeld := r.formalHold(req.role)
	parent := filepath.Join(r.config.DataDir, "runs")
	if err := os.MkdirAll(parent, 0700); err != nil {
		respond(agent.FormalExecutionReport{}, domain.Fail("conflict", "本机诊断工作区不可用"))
		return
	}
	dir, err := os.MkdirTemp(parent, "formal-probe-")
	if err != nil {
		respond(agent.FormalExecutionReport{}, domain.Fail("conflict", "本机诊断工作区不可用"))
		return
	}
	work := filepath.Join(dir, "工作区")
	if err = os.Mkdir(work, 0700); err != nil {
		_ = os.RemoveAll(dir)
		respond(agent.FormalExecutionReport{}, domain.Fail("conflict", "本机诊断工作区不可用"))
		return
	}
	marker := filepath.Join(r.config.DataDir, "preflight-unknown.json")
	if err = writePrivateJSON(marker, struct{ Code, Workspace string }{"formal_execution", filepath.Base(dir)}); err != nil {
		_ = os.RemoveAll(dir)
		respond(agent.FormalExecutionReport{}, domain.Fail("conflict", "无可确认的正式诊断记录"))
		return
	}
	if err = r.git.Init(req.ctx, work, false); err != nil {
		// A Git process with unknown stop must preserve the same fence.
		if !errors.Is(err, process.ErrTreeNotStopped) {
			_ = os.RemoveAll(dir)
			_ = os.Remove(marker)
		}
		respond(agent.FormalExecutionReport{}, domain.Fail("conflict", "合成 Git 工作区准备失败"))
		return
	}
	def, _ := r.registry.Resolve("codex")
	configBefore := r.preflightConfigKey(domain.Capability{Tool: "codex"}, def, req.role)
	report := r.registry.DiagnoseFormalExecution(req.ctx, agent.Request{Tool: "codex", Executable: r.config.Executables["codex"], Role: req.role, Model: req.model, ReasoningEffort: req.effort, WorkDir: work})
	if configBefore != r.preflightConfigKey(domain.Capability{Tool: "codex"}, def, req.role) {
		report.Ready = false
		report.Code = "formal_configuration_changed"
	}
	report = preserveApprovalMismatch(prior, priorHeld, report)
	if report.TreeStopped {
		if err = os.RemoveAll(dir); err == nil {
			err = os.Remove(marker)
		}
		if err != nil {
			respond(report, domain.Fail("conflict", "本机诊断停止记录清理未确认"))
			return
		}
		if report.Ready {
			if err = r.commitFormalRecovery(req.role, prior, priorHeld, report, os.Remove); err != nil {
				report.Ready = false
				report.Code = "diagnostic_unavailable"
				respond(report, domain.Fail("conflict", "未能保存本机正式诊断恢复结果，原角色拒绝记录仍保留"))
				return
			}
			// Publish pending to retire any old positive or negative cached
			// sample, then run normal independent role preflight again.
			r.reprobeAfterFailure.Store(true)
			r.recordCodexRoleSuccess(req.role, true)
		} else {
			code := report.Code
			if code == "formal_approval_unverified" && priorHeld && prior.Code == "windows_approval_policy_mismatch" {
				code = prior.Code
			} else if !formalFailureCode(code) {
				code = "windows_command_not_started"
			}
			next := formalExecutionHold{Code: code, Model: req.model, Effort: req.effort, At: time.Now().UTC(), RunID: prior.RunID}
			// Retain the original formal refusal across a failed synthetic check.
			// Only an affirmative stronger approval-policy conflict may replace
			// its hold category; the original Run history remains separate.
			if priorHeld && next.Code != "windows_approval_policy_mismatch" {
				next = prior
			}
			if err = writePrivateJSON(r.formalHoldPath(req.role), retainStrongestFormalHold(prior, priorHeld, next)); err != nil {
				r.formalHoldWriteFailed.Store(true)
				respond(report, domain.Fail("conflict", "未能保存诊断失败记录"))
				return
			}
		}
	}
	respond(report, nil)
}

func (r *Runner) formalEvidence() []domain.NodeFormalEvidence {
	var out []domain.NodeFormalEvidence
	view := r.FormalDiagnosticStatus()
	for _, role := range []string{"implement", "review"} {
		if hold, ok := r.formalHold(role); ok {
			out = append(out, domain.NodeFormalEvidence{Role: role, State: "blocked", Code: hold.Code})
		} else if view.State == "complete" && view.Role == role && view.Code == "" && view.Report.Ready {
			out = append(out, domain.NodeFormalEvidence{Role: role, State: "verified", Code: "ready", ApprovalObservation: view.Report.ApprovalObservation})
		}
	}
	return out
}

// A successful file probe cannot disprove an observed conflicting approval
// policy if the replacement CLI does not report its actual policy.
func preserveApprovalMismatch(prior formalExecutionHold, held bool, report agent.FormalExecutionReport) agent.FormalExecutionReport {
	if held && prior.Code == "windows_approval_policy_mismatch" && report.Ready && report.ApprovalObservation != "matches" {
		report.Ready = false
		report.Code = "formal_approval_unverified"
	}
	return report
}

// A failed repeat (including a separate in-flight Run) is not affirmative
// proof of an earlier policy mismatch being resolved. Retain the original
// model/effort and conflict until the explicit diagnostic clears it.
func retainStrongestFormalHold(prior formalExecutionHold, held bool, next formalExecutionHold) formalExecutionHold {
	if held && prior.Code == "windows_approval_policy_mismatch" {
		return prior
	}
	return next
}

// Persist the exact successful stopped readback before removing the old local
// refusal. A crash at either side of this ordering cannot lose the RunID or
// fabricate recovery. The still-held role masks any pending proof in reports.
func (r *Runner) commitFormalRecovery(role string, prior formalExecutionHold, priorHeld bool, report agent.FormalExecutionReport, remove func(string) error) error {
	r.formalState.holdMu.Lock()
	defer r.formalState.holdMu.Unlock()
	current, held := r.formalHold(role)
	if held != priorHeld || held && current != prior {
		return errors.New("formal hold changed during diagnostic")
	}
	if held && prior.RunID != "" && !domain.ChatIdentifier.MatchString(prior.RunID) {
		return errors.New("formal hold recovery identity invalid")
	}
	if !report.Ready || report.Code != "ready" || !report.TreeStopped || !report.CommandVerified || report.ProcessExit != 0 || report.ApprovalObservation == "mismatch" || held && prior.Code == "windows_approval_policy_mismatch" && report.ApprovalObservation != "matches" {
		return errors.New("formal recovery proof incomplete")
	}
	if e := r.recordFormalDiagnostic(role, prior.RunID, report, nil); e != nil {
		return e
	}
	if held {
		if e := remove(r.formalHoldPath(role)); e != nil {
			return e
		}
	}
	return nil
}
