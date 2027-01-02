package runner

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"coordica/internal/agent"
	"coordica/internal/domain"
)

func TestFormalHistorySeparatesTaskAndDiagnosticAcrossRestart(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { respond(w, nil) }))
	defer server.Close()
	r := testRunner(t, server)
	r.windowsPreflight = true
	run := domain.Run{ID: "run_original", Tool: "codex", Kind: "implement", Model: "model-a", ReasoningEffort: "high"}
	inner := -1
	result := agent.Result{ExitCode: 0, TreeStopped: true, ApprovalObservation: "not_reported", ExecutionEvidence: &agent.ExecutionFailureEvidence{Code: "windows_helper_init_failed", Role: "implement", Stage: "formal_command", Source: "command_event", InternalExit: &inner, ProcessExit: 0, TreeStopped: true, ApprovalObservation: "not_reported"}}
	if err := r.rememberFormalFailure(run, &agent.ExecutionPreflightError{Code: "windows_helper_init_failed", TreeStopped: true}, result); err != nil {
		t.Fatal(err)
	}
	history := r.formalHistory()
	if len(history) != 1 || history[0].Role != "implement" || history[0].LastTaskFailure == nil {
		t.Fatal(history)
	}
	original := history[0].LastTaskFailure
	if original.RunID != run.ID || original.Source != "task" || original.InternalExit == nil || *original.InternalExit != -1 || original.ProcessExit == nil || *original.ProcessExit != 0 || original.Stage != "formal_command" {
		t.Fatal(original)
	}
	// Failed diagnostic is separate and cannot alter the original evidence
	// or the other role. No synthetic diagnostic consumes a business Run.
	r.recordFormalDiagnostic("implement", run.ID, agent.FormalExecutionReport{Code: "formal_command_unverified", TreeStopped: true, ProcessExit: 0}, nil)
	r.recordFormalDiagnostic("review", "", agent.FormalExecutionReport{Code: "ready", Ready: true, TreeStopped: true, CommandVerified: true, ProcessExit: 0, ApprovalObservation: "matches"}, nil)
	restored, e := New(r.config)
	if e != nil {
		t.Fatal(e)
	}
	restored.windowsPreflight = true
	h := restored.formalHistory()
	if len(h) != 2 || h[0].LastTaskFailure == nil || h[0].LastTaskFailure.Code != original.Code || !h[0].LastTaskFailure.ObservedAt.Equal(original.ObservedAt) || h[0].LastDiagnostic == nil || h[0].LastDiagnostic.Code != "formal_command_unverified" || h[0].LastDiagnostic.RecoveryRunID != "" || h[1].LastTaskFailure != nil || !h[1].LastDiagnostic.Ready {
		t.Fatal(h)
	}
	hold, held := restored.formalHold("implement")
	if !held || hold.RunID != run.ID || hold.Code != original.Code {
		t.Fatal(hold)
	}
	if _, ok := restored.formalHold("review"); ok {
		t.Fatal("other role blocked")
	}
	if e := restored.commitFormalRecovery("implement", hold, true, agent.FormalExecutionReport{Code: "ready", Ready: true, TreeStopped: true, CommandVerified: true, ApprovalObservation: "matches"}, os.Remove); e != nil {
		t.Fatal(e)
	}
	h = restored.formalHistory()
	if !h[0].LastDiagnostic.Ready || h[0].LastDiagnostic.RecoveryRunID != run.ID || !h[0].LastTaskFailure.ObservedAt.Equal(original.ObservedAt) {
		t.Fatal(h)
	}
}

func TestFormalHistoryIgnoresRawOrOrdinaryFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { respond(w, nil) }))
	defer server.Close()
	r := testRunner(t, server)
	r.windowsPreflight = true
	run := domain.Run{ID: "run_fixture", Tool: "codex", Kind: "review"}
	// A positive ordinary command failure advisory is not typed host refusal.
	if e := r.rememberFormalFailure(run, agent.ErrProtocol, agent.Result{ExecutionEvidence: &agent.ExecutionFailureEvidence{Code: "formal_command_failed", Stage: "formal_command", Source: "command_event", Role: "review"}}); e != nil {
		t.Fatal(e)
	}
	if h := r.formalHistory(); len(h) != 0 {
		t.Fatal(h)
	}
	if e := r.rememberFormalFailure(run, &agent.ExecutionPreflightError{Code: "windows_helper_canceled", TreeStopped: true}, agent.Result{ExecutionEvidence: &agent.ExecutionFailureEvidence{Code: "windows_helper_canceled", Stage: "secret path", Source: "token", Role: "review"}}); e != nil {
		t.Fatal(e)
	}
	h := r.formalHistory()
	if len(h) != 1 || h[0].LastTaskFailure.Stage != "unknown" || h[0].LastTaskFailure.EvidenceSource != "unknown" {
		t.Fatal(h)
	}
}

func TestFormalRecoveryProofPersistsBeforeGateRemovalAcrossCrash(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { respond(w, nil) }))
	defer server.Close()
	r := testRunner(t, server)
	r.windowsPreflight = true
	run := domain.Run{ID: "run_crash_fixture", Tool: "codex", Kind: "implement", Model: "model-a", ReasoningEffort: "high"}
	if e := r.rememberFormalFailure(run, &agent.ExecutionPreflightError{Code: "windows_approval_policy_mismatch", TreeStopped: true}); e != nil {
		t.Fatal(e)
	}
	hold, held := r.formalHold("implement")
	if !held || hold.RunID != run.ID {
		t.Fatal(hold)
	}
	proof := agent.FormalExecutionReport{Code: "ready", Ready: true, CommandVerified: true, TreeStopped: true, ProcessExit: 0, ApprovalObservation: "matches"}
	originalHistory := r.readFormalHistory("implement")
	if originalHistory.LastTaskFailure == nil || originalHistory.LastTaskFailure.RunID != run.ID {
		t.Fatal(originalHistory)
	}
	// Force a write failure by occupying the history filename with a directory.
	// The removal callback must not be reached.
	if e := os.Remove(r.formalHistoryPath("implement")); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(r.formalHistoryPath("implement"), 0700); e != nil {
		t.Fatal(e)
	}
	called := false
	if e := r.commitFormalRecovery("implement", hold, true, proof, func(path string) error { called = true; return os.Remove(path) }); e == nil || called {
		t.Fatal("gate removal attempted before durable proof", e, called)
	}
	if got, held := r.formalHold("implement"); !held || got != hold {
		t.Fatal("write failure lost hold", got)
	}
	if e := os.Remove(r.formalHistoryPath("implement")); e != nil {
		t.Fatal(e)
	}
	if e := writePrivateJSON(r.formalHistoryPath("implement"), originalHistory); e != nil {
		t.Fatal(e)
	}
	// Simulate a crash/failure after durable write but before removal. Inspect
	// the actual persisted payload at the removal boundary, not a mock flag.
	crash := errors.New("synthetic interruption")
	if e := r.commitFormalRecovery("implement", hold, true, proof, func(path string) error {
		var disk domain.NodeFormalHistory
		if e := readJSON(r.formalHistoryPath("implement"), &disk); e != nil || disk.LastDiagnostic == nil || disk.LastDiagnostic.RecoveryRunID != run.ID || !disk.LastDiagnostic.Ready {
			t.Fatal("proof not durable at gate removal", disk, e)
		}
		return crash
	}); !errors.Is(e, crash) {
		t.Fatal(e)
	}
	restored, e := New(r.config)
	if e != nil {
		t.Fatal(e)
	}
	restored.windowsPreflight = true
	if got, held := restored.formalHold("implement"); !held || got != hold {
		t.Fatal("interruption lost gate", got)
	}
	pending := restored.readFormalHistory("implement")
	if pending.LastDiagnostic == nil || pending.LastDiagnostic.RecoveryRunID != run.ID {
		t.Fatal("interruption lost exact proof", pending)
	}
	// The outstanding local hold masks a pending receipt for Center until a
	// fresh successful probe verifies this same role and removes the gate.
	for _, reported := range restored.formalHistory() {
		if reported.Role == "implement" && reported.LastDiagnostic != nil && reported.LastDiagnostic.Ready {
			t.Fatal("advertised proof while local gate still held")
		}
	}
	if e = restored.commitFormalRecovery("implement", hold, true, proof, os.Remove); e != nil {
		t.Fatal(e)
	}
	reopened, e := New(r.config)
	if e != nil {
		t.Fatal(e)
	}
	if _, held := reopened.formalHold("implement"); held {
		t.Fatal("successful recovery gate not removed")
	}
	out := reopened.formalHistory()
	if len(out) != 1 || out[0].LastDiagnostic == nil || out[0].LastDiagnostic.RecoveryRunID != run.ID || !out[0].LastDiagnostic.Ready || out[0].LastTaskFailure == nil || !out[0].LastTaskFailure.ObservedAt.Equal(originalHistory.LastTaskFailure.ObservedAt) {
		t.Fatal("restart lost recovery proof", out)
	}
}
