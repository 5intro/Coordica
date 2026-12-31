package runner

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/agent"
	"coordica/internal/process"
)

func TestLocalExecutionFailureHoldsOriginalImplementationWithoutRetry(t *testing.T) {
	for _, stopped := range []bool{true, false} {
		t.Run(map[bool]string{true: "stopped", false: "unknown"}[stopped], func(t *testing.T) {
			f := newIntentFixture(t)
			var private = "fixture-private-environment-detail"
			f.r.execute = func(context.Context, agent.Request, func(agent.Event)) (agent.Result, error) {
				var cause error = &agent.ExecutionPreflightError{Code: "windows_sandbox_probe_failed", Detail: private, TreeStopped: stopped}
				if !stopped {
					cause = errors.Join(cause, process.ErrTreeNotStopped)
				}
				return agent.Result{ExitCode: -1, TreeStopped: stopped, OutputText: private}, cause
			}
			f.perform(context.Background())
			snap := f.snapshot(t)
			if len(snap.Candidates) != 0 || len(snap.Runs) != 1 || snap.Tasks[0].HoldReason != "human_decision" ||
				snap.Tasks[0].Repairs != 0 || snap.Tasks[0].Retries != 0 || snap.Runs[0].Quiescent != stopped ||
				snap.Runs[0].FailureKind != "environment_unready" || !strings.Contains(snap.Runs[0].Detail, "environment_unready") || strings.Contains(snap.Runs[0].Detail, private) {
				t.Fatalf("unexpected local failure state: tasks=%+v runs=%+v candidates=%+v", snap.Tasks, snap.Runs, snap.Candidates)
			}
		})
	}
}

func TestLocalExecutionFailureDoesNotRetryFixedReview(t *testing.T) {
	f, _ := newReviewRetryFixture(t)
	original := f.snapshot(t).Candidates[0]
	first := reviewRetryClaim(t, f)
	performProtocolReview(t, f, first, func(context.Context, agent.Request, func(agent.Event)) (agent.Result, error) {
		return agent.Result{TreeStopped: true, ExitCode: 0, SessionID: "fixture-session"}, errors.Join(agent.ErrProtocol, agent.ErrExecutionCommandDenied)
	})
	snap := f.snapshot(t)
	if !reflect.DeepEqual(original, snap.Candidates[0]) || snap.Tasks[0].HoldReason != "human_decision" ||
		snap.Tasks[0].Retries != 0 || snap.Tasks[0].Repairs != 0 {
		t.Fatal("local failure became review retry or changed candidate", snap.Tasks, snap.Candidates)
	}
	if next := reviewRetryClaim(t, f); next != nil {
		t.Fatal("unexpected automatic review retry", next)
	}
}

// The preflight adapter returns caller cancellation separately from its local
// environment failure classification, with independent tree-stop evidence.
func TestLocalPreflightCallerCancellationReceiptsRetainStopFence(t *testing.T) {
	for _, stopped := range []bool{true, false} {
		t.Run(map[bool]string{true: "stopped", false: "unknown"}[stopped], func(t *testing.T) {
			f := newIntentFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f.r.execute = func(context.Context, agent.Request, func(agent.Event)) (agent.Result, error) {
				cancel()
				var cause error = context.Canceled
				if !stopped {
					cause = errors.Join(cause, process.ErrTreeNotStopped)
				}
				return agent.Result{ExitCode: -1, TreeStopped: stopped}, cause
			}
			f.perform(ctx)
			snap := f.snapshot(t)
			// Ordinary confirmed cancellation may consume one existing retry
			// allowance; an unconfirmed stop must retain its original fence.
			wantState, wantRetries := "lost", 0
			if stopped {
				wantState, wantRetries = "stopped", 1
			}
			if len(snap.Candidates) != 0 || len(snap.Runs) != 1 || snap.Runs[0].State != wantState ||
				snap.Runs[0].Quiescent != stopped || snap.Tasks[0].HoldReason == "human_decision" ||
				snap.Tasks[0].Repairs != 0 || snap.Tasks[0].Retries != wantRetries {
				t.Fatalf("caller cancellation became terminal failure: tasks=%+v runs=%+v", snap.Tasks, snap.Runs)
			}
			if !stopped && snap.Tasks[0].CurrentRunID != snap.Runs[0].ID {
				t.Fatal("unknown original probe process lost its task fence", snap.Tasks, snap.Runs)
			}
		})
	}
}
