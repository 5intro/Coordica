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
				!strings.Contains(snap.Runs[0].Detail, "windows_sandbox_probe_failed") || strings.Contains(snap.Runs[0].Detail, private) {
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
