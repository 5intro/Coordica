package app

import (
	"testing"

	"coordica/internal/domain"
)

func TestTerminalFailureNeverRequeuesEvenWithRecoveryBudget(t *testing.T) {
	for _, test := range []struct {
		name, state  string
		stopped      bool
		expiredLease bool
	}{
		{name: "quiescent", state: "failed", stopped: true},
		{name: "unknown process tree", state: "lost"},
		{name: "quiescent after lease expiry", state: "stopped", stopped: true, expiredLease: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newServiceFixture(t)
			assignment := f.claim(t, "terminal-failure-claim")
			if assignment == nil || assignment.Task.MaxRepairs == 0 || assignment.Task.MaxRetries == 0 {
				t.Fatal("expected an implementation with automatic recovery allowance")
			}
			if test.expiredLease {
				f.now = assignment.Run.LeaseUntil
			}
			receipt := domain.CompleteRequest{Generation: assignment.Run.Generation, Status: domain.CompletionTerminalFailure,
				ElapsedSeconds: 1, Quiescent: test.stopped, Detail: "explicit native rejection"}
			completed, err := f.s.Complete(t.Context(), f.node, "terminal-failure-complete", assignment.Run.ID, receipt)
			run := decodeTest[domain.Run](t, completed, err)
			if run.State != test.state || run.Quiescent != test.stopped || run.Detail != receipt.Detail {
				t.Fatalf("unexpected result: %+v", run)
			}
			if !test.stopped {
				f.confirmRecoveryStop(t, run.ID, "known-stop-after-terminal-failure")
			}
			snapshot := f.snapshot(t)
			task := snapshot.Tasks[0]
			if task.HoldReason != "human_decision" || task.Repairs != 0 || task.Retries != 0 ||
				len(snapshot.Runs) != 1 || len(snapshot.Candidates) != 0 || f.claim(t, "terminal-failure-recheck") != nil {
				t.Fatalf("terminal failure reopened work: %+v", task)
			}
		})
	}
}
