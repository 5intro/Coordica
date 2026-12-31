package runner

import (
	"context"
	"errors"

	"coordica/internal/agent"
	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/process"
)

// Fixed machine evidence; never classify errors using model prose. Scope and
// no-change use actual Git checks, not an Agent claim of completion.
func classifiedExecutionFailure(err error) string {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ""
	}
	switch {
	case errors.Is(err, agent.ErrExecutionPreflight):
		return "environment_unready"
	case errors.Is(err, agent.ErrExecutionStartupEncoding), errors.Is(err, agent.ErrExecutionNetwork):
		return "environment_unready"
	case errors.Is(err, agent.ErrExecutionCommandDenied):
		return "command_denied"
	case errors.Is(err, process.ErrTreeNotStopped):
		return ""
	case errors.Is(err, gitops.ErrOutOfScope):
		return "scope_violation"
	case errors.Is(err, gitops.ErrNoChanges):
		return "business_no_change"
	default:
		return "execution_failed"
	}
}
func setExecutionFailure(completion *domain.CompleteRequest, err error) {
	if completion.Status == "stopped" {
		return
	}
	code := classifiedExecutionFailure(err)
	completion.ExecutionFailureCode = code
	if code == "environment_unready" || code == "command_denied" || code == "scope_violation" {
		completion.Status = domain.CompletionTerminalFailure
	}
}
