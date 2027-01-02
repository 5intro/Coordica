package agent

import (
	"context"
	"errors"
	"time"

	"coordica/internal/process"
)

// ExecutionFailureEvidence is bounded local adapter evidence, not a model
// conclusion or a task recovery authorization. No command, raw message,
// environment, path, proxy address or credential is serialized.
type ExecutionFailureEvidence struct {
	Code                string    `json:"code"`
	Stage               string    `json:"stage"`
	Source              string    `json:"source"`
	Role                string    `json:"role"`
	ObservedAt          time.Time `json:"observed_at"`
	InternalExit        *int      `json:"internal_exit,omitempty"`
	ProcessExit         int       `json:"process_exit"`
	TreeStopped         bool      `json:"tree_stopped"`
	ApprovalObservation string    `json:"approval_observation,omitempty"`
}

func evidenceRole(role string) string {
	switch role {
	case "implement", "review", "reviewer", "leader":
		return role
	default:
		return "unknown"
	}
}

func newExecutionEvidence(req Request, code, stage, source string, internal *int) *ExecutionFailureEvidence {
	var copied *int
	if internal != nil {
		v := *internal
		copied = &v
	}
	return &ExecutionFailureEvidence{Code: code, Stage: stage, Source: source, Role: evidenceRole(req.Role), ObservedAt: time.Now().UTC(), InternalExit: copied, ProcessExit: -1}
}

// Preserve the first equally specific original failure; a later generic
// negative status must never replace actual helper cancellation/init evidence.
func preferExecutionEvidence(prior, next *ExecutionFailureEvidence) *ExecutionFailureEvidence {
	if next == nil {
		return prior
	}
	if prior == nil || evidenceRank(next.Code) > evidenceRank(prior.Code) {
		return next
	}
	return prior
}
func evidenceRank(code string) int {
	switch code {
	case "windows_helper_canceled", "windows_helper_init_failed", "windows_helper_timeout":
		return 5
	case "windows_approval_policy_mismatch":
		return 4
	case "windows_command_denied", "windows_startup_encoding":
		return 3
	case "windows_network":
		return 2
	case "windows_command_not_started":
		return 1
	default:
		return 0
	}
}

func executionResultEvidence(req Request, res Result, err error, stage, source string) *ExecutionFailureEvidence {
	code := ExecutionFailureCode(err)
	if code == "" {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			code = "formal_execution_timeout"
		case errors.Is(err, context.Canceled):
			code = "formal_execution_canceled"
		case errors.Is(err, process.ErrTreeNotStopped):
			code = "formal_stop_unconfirmed"
		default:
			code = "formal_execution_failed"
		}
	}
	ev := newExecutionEvidence(req, code, stage, source, nil)
	ev.ProcessExit, ev.TreeStopped, ev.ApprovalObservation = res.ExitCode, res.TreeStopped, res.ApprovalObservation
	return ev
}
