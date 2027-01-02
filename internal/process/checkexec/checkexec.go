// Package checkexec runs finite command suites. It knows no tasks, database,
// HTTP, Git state or model protocol; callers supply the isolated workspace.
package checkexec

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"coordica/internal/domain"
	"coordica/internal/process"
)

func Run(ctx context.Context, dir string, checks []domain.Check, env []string) ([]domain.CheckResult, bool, error) {
	return runChecks(ctx, dir, checks, env, false, false)
}

// Continue across independent checks only when Owner explicitly chooses it.
// Unknown stop, canceled context, and timeout still stop the suite.
func RunIndependent(ctx context.Context, dir string, checks []domain.Check, env []string, independent bool) ([]domain.CheckResult, bool, error) {
	return runChecks(ctx, dir, checks, env, independent, true)
}
func runChecks(ctx context.Context, dir string, checks []domain.Check, env []string, independent, diagnostics bool) ([]domain.CheckResult, bool, error) {
	results := make([]domain.CheckResult, 0, len(checks))
	var first error
	for _, check := range checks {
		if ctx.Err() != nil {
			return results, true, ctx.Err()
		}
		diag := &domain.CheckDiagnostic{Stage: "inputs", Runtime: check.Runtime, WorkingDirectory: ".", RequiredPaths: append([]string{}, check.RequiredPaths...), AssertionState: "not_reached"}
		var persisted *domain.CheckDiagnostic
		if diagnostics || check.Runtime != "" {
			persisted = diag
		}
		if err := requiredInputs(dir, check); err != nil {
			var f *Failure
			if errors.As(err, &f) {
				diag.FailureKind = f.Kind
			}
			results = append(results, domain.CheckResult{Name: check.Name, ExitCode: -1, Output: err.Error(), Diagnostic: persisted})
			if !independent {
				return results, true, err
			}
			if first == nil {
				first = err
			}
			continue
		}
		started := time.Now()
		remaining := time.Duration(check.TimeoutSeconds) * time.Second
		if check.Runtime != "" {
			diag.Stage = "runtime_preflight"
			v, quiet, err := runtimeVersion(ctx, dir, check, env)
			if err != nil {
				diag.FailureKind = "check_environment"
				failure := &Failure{Kind: "check_environment", Check: check.Name, Cause: err}
				results = append(results, domain.CheckResult{Name: check.Name, ExitCode: -1, Output: failure.Error(), Diagnostic: persisted})
				if !quiet || ctx.Err() != nil || !independent {
					return results, quiet, failure
				}
				if first == nil {
					first = failure
				}
				continue
			}
			diag.RuntimeVersion = v
			remaining -= time.Since(started)
			if remaining <= 0 {
				diag.FailureKind = "check_timeout"
				failure := &Failure{Kind: "check_timeout", Check: check.Name, Cause: context.DeadlineExceeded}
				results = append(results, domain.CheckResult{Name: check.Name, ExitCode: -1, Output: failure.Error(), Diagnostic: persisted})
				return results, true, failure
			}
		}
		diag.Stage = "command_start"
		checkCtx, cancel := context.WithTimeout(ctx, remaining)
		result := domain.CheckResult{Name: check.Name, ExitCode: -1, Diagnostic: persisted}
		session, err := process.Start(checkCtx, process.Spec{Executable: check.Command, Args: check.Args, Dir: dir, Env: env, GracePeriod: 2 * time.Second, DrainTimeout: 2 * time.Second})
		kind := "check_start"
		quiet := !errors.Is(err, process.ErrTreeNotStopped)
		if err == nil {
			kind = "check_failed"
			diag.Stage = "command_execution"
			diag.AssertionState = "unknown" // Exit code alone is not assertion evidence.
			var output strings.Builder
			for event := range session.Output() {
				remaining := (256 << 10) - output.Len()
				if remaining > 0 {
					line := string(event.Line) + "\n"
					if len(line) > remaining {
						line = line[:remaining]
					}
					output.WriteString(line)
				}
			}
			outcome, waitErr := session.Wait()
			quiet = outcome.TreeStopped
			result.ExitCode = outcome.ExitCode
			result.Output = output.String()
			result.Passed = waitErr == nil && outcome.ExitCode == 0 && quiet && checkCtx.Err() == nil
			err = waitErr
		} else {
			result.Output = err.Error()
		}
		if checkCtx.Err() != nil {
			err = checkCtx.Err()
			kind = "check_timeout"
		}
		cancel()
		result.DurationSeconds = int64(time.Since(started) / time.Second)
		results = append(results, result)
		if !result.Passed {
			if err == nil {
				err = fmt.Errorf("command exited unsuccessfully")
			}
			diag.FailureKind = kind
			failure := &Failure{Kind: kind, Check: check.Name, Cause: fmt.Errorf("exit %d: %w", result.ExitCode, err)}
			if !independent || !quiet || ctx.Err() != nil || kind == "check_timeout" {
				return results, quiet, failure
			}
			if first == nil {
				first = failure
			}
		}
	}
	return results, true, first
}
