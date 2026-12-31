package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestInitializationFailureCategoryUsesFiniteSafeProjection(t *testing.T) {
	for _, tc := range []struct {
		stage, detail, failure                               string
		timeout, cancelled, malformed, authorized, unchanged bool
		want, phase                                          string
	}{
		{"source_read", "secret path /private/fixture", "", false, false, false, true, false, "source_read", "source_read"},
		{"snapshot_prepare", "private fixture", "", false, false, false, true, true, "snapshot_prepare", "snapshot_prepare"},
		{"leader", "private prompt", "", true, false, true, true, true, "timeout", "leader"},
		{"leader", "private prompt", "", false, true, true, true, true, "cancelled", "leader"},
		{"leader", "", "", false, false, true, true, true, "malformed_result", "validation"},
		{"leader", "approval request failed: private credential", "", false, false, true, true, true, "approval", "leader"},
		{"leader", "private diagnostic", "windows_sandbox_unverified", false, false, false, true, true, "sandbox", "leader"},
	} {
		r := initializationReceipt{FailureStage: tc.stage, Outcome: PlanningOutcome{Error: tc.detail, FailureCode: tc.failure}}
		code, stage := initFailureCode(r, tc.timeout, tc.cancelled, tc.malformed, tc.authorized, tc.unchanged)
		if code != tc.want || stage != tc.phase {
			t.Fatal(code, stage)
		}
	}
}

func TestInitializationWorkerProjectsReadApprovalMalformedWithoutRawDetails(t *testing.T) {
	for _, category := range []string{"source_read", "approval", "malformed_result"} {
		t.Run(category, func(t *testing.T) {
			s, a, source := initFixture(t)
			requestInit(t, s, a, "existing")
			if category == "source_read" {
				source.ReadErr = errors.New("private-fixture-path")
			}
			w := InitializationWorker{Service: s, Executor: planningExecFunc(func(_ context.Context, _, _ string) (PlanningOutcome, error) {
				if category == "approval" {
					return PlanningOutcome{TreeStopped: true, ElapsedSeconds: 2}, errors.New("approval request failed private-fixture-path")
				}
				return PlanningOutcome{TreeStopped: true, ElapsedSeconds: 2, Output: "private-fixture-prompt"}, nil
			})}
			if err := w.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			v, err := s.Initialization(context.Background(), a)
			if err != nil {
				t.Fatal(err)
			}
			if v.Status != "draft" || v.OperationFailureCode != category || v.OperationAttempt != 1 || v.OperationElapsedSeconds < 1 {
				t.Fatal(v)
			}
			raw, _ := json.Marshal(v)
			if strings.Contains(string(raw), "private-fixture") {
				t.Fatal("private adapter detail leaked")
			}
		})
	}
}

func TestInitializationProcessFailureClassifiesWithoutRawDetail(t *testing.T) {
	s, a, _ := initFixture(t)
	requestInit(t, s, a, "existing")
	w := InitializationWorker{Service: s, Executor: planningExecFunc(func(_ context.Context, _, _ string) (PlanningOutcome, error) {
		return PlanningOutcome{TreeStopped: true, ElapsedSeconds: 2}, errors.New("process exited unexpectedly: private fixture")
	})}
	if err := w.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	current, err := s.Initialization(context.Background(), a)
	if err != nil || current.OperationFailureCode != "leader_failed" || strings.Contains(current.Detail, "private fixture") {
		t.Fatal(current, err)
	}
}
