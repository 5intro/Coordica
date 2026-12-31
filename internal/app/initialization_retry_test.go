package app

import (
	"context"
	"coordica/internal/domain"
	"encoding/json"
	"testing"
	"time"
)

func TestInitializationTimeoutRequiresExplicitNewGrant(t *testing.T) {
	s, a, _ := initFixture(t)
	ctx := context.Background()
	one := int64(1)
	raw, err := s.RequestInitialization(ctx, a, "initial", domain.InitializationRequest{Kind: "existing", TimeoutSeconds: &one})
	v := decodeTest[domain.Initialization](t, raw, err)
	if v.OperationTimeoutSeconds != 1 {
		t.Fatal(v)
	}
	w := InitializationWorker{Service: s, Executor: planningExecFunc(func(ctx context.Context, _, _ string) (PlanningOutcome, error) {
		<-ctx.Done()
		return PlanningOutcome{TreeStopped: true, ElapsedSeconds: 1}, ctx.Err()
	})}
	if err = w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	failed, _ := s.Initialization(ctx, a)
	op, err := s.InitializationOperation(ctx, a)
	p, _ := s.Project(ctx)
	if err != nil || failed.Status != "draft" || !failed.OperationTimedOut || failed.OperationFailureCode != "timeout" || !op.Settled || op.Attempt != 1 || p.ReservedSeconds != 0 || p.UsedSeconds < 1 {
		t.Fatal(failed, op, p, err)
	}
	original := op
	newGrant := int64(720)
	raw, err = s.RequestInitialization(ctx, a, "explicit-retry", domain.InitializationRequest{ExpectedVersion: failed.Version, Kind: failed.Kind, TimeoutSeconds: &newGrant, RetryOperationID: failed.OperationID})
	next := decodeTest[domain.Initialization](t, raw, err)
	if next.OperationID == original.ID || next.OperationTimeoutSeconds != 720 || next.OperationTimedOut || next.SourceSHA != failed.SourceSHA {
		t.Fatal(next)
	}
	// Replaying the original request must not mint another analysis.
	raw, err = s.RequestInitialization(ctx, a, "explicit-retry", domain.InitializationRequest{ExpectedVersion: failed.Version, Kind: failed.Kind, TimeoutSeconds: &newGrant, RetryOperationID: failed.OperationID})
	replay := decodeTest[domain.Initialization](t, raw, err)
	if replay.OperationID != next.OperationID {
		t.Fatal(replay)
	}
	successful := initResult(t, s, true)
	output, _ := json.Marshal(successful)
	w.Executor = planningExecFunc(func(ctx context.Context, _, _ string) (PlanningOutcome, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) < 719*time.Second || time.Until(deadline) > 721*time.Second {
			t.Fatal(deadline)
		}
		return PlanningOutcome{TreeStopped: true, ElapsedSeconds: 2, Output: string(output)}, nil
	})
	if err = w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	ready, _ := s.Initialization(ctx, a)
	if ready.Status != "awaiting_owner" {
		t.Fatal(ready)
	}
	raw, err = s.AnswerInitialization(ctx, a, "feedback", domain.InitializationAnswer{ExpectedVersion: ready.Version, OriginalText: "fixture", Source: domain.ChatSource{SessionID: "owner", MessageID: "feedback"}})
	feedback := decodeTest[domain.Initialization](t, raw, err)
	if feedback.OperationTimeoutSeconds != 720 {
		t.Fatal(feedback)
	}
	p, _ = s.Project(ctx)
	if p.ReservedSeconds != 0 || !p.Paused {
		t.Fatal(p)
	}
}

func TestInitializationTimedOutUnknownTreeCannotRetry(t *testing.T) {
	s, a, _ := initFixture(t)
	ctx := context.Background()
	one := int64(1)
	raw, err := s.RequestInitialization(ctx, a, "initial-unknown", domain.InitializationRequest{Kind: "existing", TimeoutSeconds: &one})
	initial := decodeTest[domain.Initialization](t, raw, err)
	w := InitializationWorker{Service: s, Executor: planningExecFunc(func(ctx context.Context, _, _ string) (PlanningOutcome, error) {
		<-ctx.Done()
		return PlanningOutcome{TreeStopped: false, ElapsedSeconds: 1}, ctx.Err()
	})}
	if err = w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	current, err := s.Initialization(ctx, a)
	op, opErr := s.InitializationOperation(ctx, a)
	if err != nil || opErr != nil || op.TreeStopped || current.OperationID != initial.OperationID {
		t.Fatal(current, op, err, opErr)
	}
	grant := int64(10)
	if _, err = s.RequestInitialization(ctx, a, "premature-retry", domain.InitializationRequest{ExpectedVersion: current.Version, Kind: current.Kind, TimeoutSeconds: &grant, RetryOperationID: current.OperationID}); err == nil {
		t.Fatal("retry accepted without stop evidence")
	}
	after, _ := s.Initialization(ctx, a)
	if after.OperationID != current.OperationID {
		t.Fatal("retry replaced live attempt")
	}
}
