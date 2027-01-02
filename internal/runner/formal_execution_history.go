package runner

import (
	"errors"
	"path/filepath"
	"time"

	"coordica/internal/agent"
	"coordica/internal/domain"
)

// Keep role admission holds separate from historical observations. A diagnostic
// must not rewrite the source Run failure, and clearing a hold must not erase it.
func (r *Runner) formalHistoryPath(role string) string {
	if role != "implement" && role != "review" {
		return ""
	}
	return filepath.Join(r.config.DataDir, "formal-execution-history-"+role+".json")
}

func (r *Runner) readFormalHistory(role string) domain.NodeFormalHistory {
	h := domain.NodeFormalHistory{Role: role}
	if readJSON(r.formalHistoryPath(role), &h) != nil || h.Role != role || !domain.ValidNodeFormalObservation(h.LastTaskFailure, "task", time.Now()) || !domain.ValidNodeFormalObservation(h.LastDiagnostic, "diagnostic", time.Now()) {
		return domain.NodeFormalHistory{Role: role}
	}
	return h
}

func (r *Runner) formalHistory() []domain.NodeFormalHistory {
	// Commit recovery takes locks in this same order. A report cannot observe
	// the interval between the durable proof and removal of the local gate.
	r.formalState.holdMu.Lock()
	defer r.formalState.holdMu.Unlock()
	r.formalState.historyMu.Lock()
	defer r.formalState.historyMu.Unlock()
	out := []domain.NodeFormalHistory{}
	for _, role := range []string{"implement", "review"} {
		h := r.readFormalHistory(role)
		// A crash after persisting proof but before removing the gate leaves the
		// original local hold intact. Keep proof on disk for recovery diagnostics,
		// but do not advertise its exact successful receipt until gate removal.
		if hold, held := r.formalHold(role); held && h.LastDiagnostic != nil && h.LastDiagnostic.Ready && h.LastDiagnostic.RecoveryRunID != "" && h.LastDiagnostic.RecoveryRunID == hold.RunID {
			h.LastDiagnostic = nil
		}
		if h.LastTaskFailure != nil || h.LastDiagnostic != nil {
			out = append(out, h)
		}
	}
	return out
}

func copyFormalClassifier(v *domain.NodeFormalObservation, e *agent.ExecutionFailureEvidence, role string) {
	if e == nil || e.Role != role || e.Code != v.Code {
		return
	}
	v.Stage = domain.SafeFormalHistoryStage(e.Stage)
	v.EvidenceSource = domain.SafeFormalHistoryEvidenceSource(e.Source)
	if e.InternalExit != nil {
		code := *e.InternalExit
		v.InternalExit = &code
	}
	v.ApprovalObservation = domain.SafeFormalHistoryApproval(e.ApprovalObservation)
}

func (r *Runner) recordTaskFormalFailure(run domain.Run, code string, result []agent.Result) {
	if !domain.ChatIdentifier.MatchString(run.ID) || r.formalHistoryPath(run.Kind) == "" {
		return
	}
	now := time.Now().UTC()
	v := &domain.NodeFormalObservation{Source: "task", Stage: "unknown", EvidenceSource: "unknown", Code: code, ObservedAt: now, RunID: run.ID}
	if len(result) == 1 {
		actual := result[0]
		exit := actual.ExitCode
		v.ProcessExit = &exit
		v.TreeStopped = actual.TreeStopped
		v.ApprovalObservation = domain.SafeFormalHistoryApproval(actual.ApprovalObservation)
		copyFormalClassifier(v, actual.ExecutionEvidence, run.Kind)
	}
	r.formalState.historyMu.Lock()
	defer r.formalState.historyMu.Unlock()
	h := r.readFormalHistory(run.Kind)
	// The exact original Run's observation is immutable on a repeat receipt.
	if h.LastTaskFailure != nil && h.LastTaskFailure.RunID == run.ID {
		return
	}
	if !domain.ValidNodeFormalObservation(v, "task", now) {
		return
	}
	h.LastTaskFailure = v
	if err := writePrivateJSON(r.formalHistoryPath(run.Kind), h); err != nil {
		r.report("execution.formal_history", "", "原任务故障历史未能保存；原角色拒绝记录仍独立生效")
		return
	}
	r.formalRuntimeDirty.Store(true)
}

func (r *Runner) recordFormalDiagnostic(role, recoveryRunID string, report agent.FormalExecutionReport, err error) error {
	if r.formalHistoryPath(role) == "" {
		return errors.New("invalid formal diagnostic role")
	}
	now := time.Now().UTC()
	v := &domain.NodeFormalObservation{Source: "diagnostic", Stage: "formal_verification", EvidenceSource: "formal_probe", ObservedAt: now, Code: domain.SafeFormalHistoryCode(report.Code), TreeStopped: report.TreeStopped, CommandVerified: report.CommandVerified, ApprovalObservation: domain.SafeFormalHistoryApproval(report.ApprovalObservation)}
	if report.Code != "" {
		exit := report.ProcessExit
		v.ProcessExit = &exit
	}
	if err != nil {
		v.Code = "diagnostic_unavailable"
	} else {
		v.Ready = report.Ready && report.TreeStopped && report.CommandVerified && report.Code == "ready"
		copyFormalClassifier(v, report.ExecutionEvidence, role)
		if v.Ready && domain.ChatIdentifier.MatchString(recoveryRunID) {
			v.RecoveryRunID = recoveryRunID
		}
	}
	if v.Code == "ready" && !v.Ready {
		v.Code = "formal_command_unverified"
	}
	r.formalState.historyMu.Lock()
	defer r.formalState.historyMu.Unlock()
	h := r.readFormalHistory(role)
	if !domain.ValidNodeFormalObservation(v, "diagnostic", now) {
		return errors.New("formal diagnostic evidence is invalid")
	}
	h.LastDiagnostic = v
	if err := writePrivateJSON(r.formalHistoryPath(role), h); err != nil {
		r.report("execution.formal_history", "", "最近正式诊断历史未能保存；不能作为角色恢复回执")
		return err
	}
	r.formalRuntimeDirty.Store(true)
	return nil
}
