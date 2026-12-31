package runner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"coordica/internal/agent"
	"coordica/internal/domain"
	"coordica/internal/gitops"
)

func TestRunnerPreflightEvidenceUsesActualRoleAndKeepsPendingClaim(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { respond(w, nil) }))
	defer server.Close()
	r := testRunner(t, server)
	r.windowsPreflight = true
	calls := 0
	r.preflight = func(_ context.Context, req agent.Request) agent.ExecutionPreflight {
		calls++
		if filepath.Base(req.WorkDir) != "工作区" || req.Executable != r.config.Executables["codex"] {
			t.Error("wrong preflight context")
		}
		if _, err := os.Stat(filepath.Join(r.config.DataDir, "preflight-unknown.json")); err != nil {
			t.Error("missing durable guard")
		}
		if req.Role == "review" {
			return agent.ExecutionPreflight{Applicable: true, TreeStopped: true, Code: "windows_sandbox_readonly_violation"}
		}
		return agent.ExecutionPreflight{Applicable: true, Ready: true, TreeStopped: true, Code: "ready"}
	}
	caps := []domain.Capability{{Tool: "codex", Version: "fixture", Available: true, Review: true}}
	r.collectExecutionPreflights(t.Context(), caps, true)
	r.preflightWorkers.Wait()
	r.collectExecutionPreflights(t.Context(), caps, true)
	r.collectExecutionPreflights(t.Context(), caps, true)
	r.preflightWorkers.Wait()
	r.preflightReceipts = r.collectExecutionPreflights(t.Context(), caps, true)
	if calls != 2 || len(r.preflightReceipts) != 2 || !r.preflightReceipts[0].Ready || r.preflightReceipts[1].Ready {
		t.Fatal("missing role preflight")
	}
	p, err := r.pendingClaim(t.Context(), caps)
	if err != nil || p.Request.ExecutionPreflightVersion != domain.ExecutionPreflightVersion || len(p.Request.ExecutionPreflights) != 2 {
		t.Fatal("proof not attached", err)
	}
	r.preflightReceipts = nil
	replay, err := r.pendingClaim(t.Context(), nil)
	if err != nil || replay.Key != p.Key || len(replay.Request.ExecutionPreflights) != 2 {
		t.Fatal("persistent request mutated", err)
	}
	if r.preflightBlocked() {
		t.Fatal("finished probe guard was not cleared")
	}
	_ = r.collectExecutionPreflights(t.Context(), caps, true)
	if calls != 2 {
		t.Fatal("cache missed")
	}
}

func TestRunnerPreflightUnknownTreeStopsNewProbeAcrossRestart(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { respond(w, nil) }))
	defer server.Close()
	r := testRunner(t, server)
	r.windowsPreflight = true
	calls := 0
	r.preflight = func(_ context.Context, req agent.Request) agent.ExecutionPreflight {
		calls++
		return agent.ExecutionPreflight{Applicable: true, Code: "windows_execution_unready"}
	}
	caps := []domain.Capability{{Tool: "codex", Available: true, Review: true}}
	r.collectExecutionPreflights(t.Context(), caps, true)
	r.preflightWorkers.Wait()
	if got := r.collectExecutionPreflights(t.Context(), caps, true); len(got) != 0 || !r.preflightBlocked() || calls != 1 {
		t.Fatal("uncertain tree should block admission")
	}
	restarted, err := New(r.Config())
	if err != nil {
		t.Fatal(err)
	}
	restarted.windowsPreflight = true
	restarted.preflight = r.preflight
	if got := restarted.collectExecutionPreflights(t.Context(), caps, true); len(got) != 0 || !restarted.preflightBlocked() || calls != 1 {
		t.Fatal("restart repeated unknown probe")
	}
	if err := restarted.maintenanceReady(); err == nil {
		t.Fatal("unknown probe allowed re-pair or maintenance")
	}

}

func TestRunnerClassifiedExecutionFailureDoesNotReadModelText(t *testing.T) {
	for _, tc := range []struct {
		err          error
		code, status string
	}{
		{agent.ErrExecutionPreflight, "environment_unready", domain.CompletionTerminalFailure},
		{agent.ErrExecutionStartupEncoding, "environment_unready", domain.CompletionTerminalFailure},
		{agent.ErrExecutionNetwork, "environment_unready", domain.CompletionTerminalFailure},
		{agent.ErrExecutionCommandDenied, "command_denied", domain.CompletionTerminalFailure},
		{gitops.ErrOutOfScope, "scope_violation", domain.CompletionTerminalFailure},
		{gitops.ErrNoChanges, "business_no_change", "failed"},
		{errors.New("command denied in prose"), "execution_failed", "failed"},
	} {
		completion := domain.CompleteRequest{Status: "failed", Quiescent: true}
		setExecutionFailure(&completion, tc.err)
		if completion.ExecutionFailureCode != tc.code || completion.Status != tc.status {
			t.Fatalf("wrong classification: %+v", completion)
		}
	}
}

func TestRunnerPreflightPendingDoesNotBlockPresenceOrStartAnotherProbe(t *testing.T) {
	presence := make(chan domain.ClaimRequest, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req domain.ClaimRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		presence <- req
		respond(w, nil)
	}))
	defer server.Close()
	r := testRunner(t, server)
	r.windowsPreflight = true
	started, release := make(chan struct{}, 2), make(chan struct{})
	defer func() { close(release); r.preflightWorkers.Wait() }()
	r.preflight = func(ctx context.Context, req agent.Request) agent.ExecutionPreflight {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return agent.ExecutionPreflight{Applicable: true, TreeStopped: true, Ready: true, Code: "ready"}
	}
	caps := []domain.Capability{{Tool: "codex", Version: "one", Available: true, Review: true}}
	// Active native work must not create a speculative probe.
	if got := r.collectExecutionPreflights(t.Context(), caps, false); len(got) != 0 || r.preflightRunning {
		t.Fatal("probe started during work")
	}
	r.preflightReceipts = r.collectExecutionPreflights(t.Context(), caps, true)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("probe did not start")
	}
	if !r.preflightBlocked() {
		t.Fatal("in-flight probe did not block admission")
	}
	if got := r.collectExecutionPreflights(t.Context(), caps, true); len(got) != 0 {
		t.Fatal("pending probe published receipt")
	}
	select {
	case <-started:
		t.Fatal("concurrent probe launched")
	default:
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := r.presence(ctx, caps); err != nil {
		t.Fatal(err)
	}
	select {
	case req := <-presence:
		if len(req.ExecutionPreflights) != 0 || req.ExecutionPreflightVersion != domain.ExecutionPreflightVersion {
			t.Fatalf("pending evidence was not missing: %+v", req)
		}
	case <-time.After(time.Second):
		t.Fatal("presence blocked by pending probe")
	}
}

func TestRunnerPreflightVersionChangeDiscardsInFlightReceipt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { respond(w, nil) }))
	defer server.Close()
	r := testRunner(t, server)
	r.windowsPreflight = true
	r.preflight = func(context.Context, agent.Request) agent.ExecutionPreflight {
		return agent.ExecutionPreflight{Applicable: true, Ready: true, TreeStopped: true, Code: "ready"}
	}
	caps := []domain.Capability{{Tool: "codex", Version: "old", Available: true}}
	r.collectExecutionPreflights(t.Context(), caps, true)
	r.preflightWorkers.Wait()
	caps[0].Version = "new"
	if got := r.collectExecutionPreflights(t.Context(), caps, true); len(got) != 0 {
		t.Fatal("old in-flight receipt reused")
	}
	r.collectExecutionPreflights(t.Context(), caps, true)
	r.preflightWorkers.Wait()
	if got := r.collectExecutionPreflights(t.Context(), caps, true); len(got) != 1 || !got[0].Ready {
		t.Fatal("new receipt missing")
	}
	t.Setenv("COORDICA_CODEX_WINDOWS_SANDBOX", "unelevated")
	if got := r.collectExecutionPreflights(t.Context(), caps, false); len(got) != 0 {
		t.Fatal("configuration change reused old readiness")
	}
}

func TestRunnerPreflightDeniedCompletionInvalidatesCachedSuccess(t *testing.T) {
	record := testRecord()
	record.Request.Status = domain.CompletionTerminalFailure
	record.Request.ExecutionFailureCode = "command_denied"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/api/v1/runs/run_test/complete" {
			t.Error("unexpected call", req.URL.Path)
		}
		respond(w, record.Assignment.Run)
	}))
	defer server.Close()
	r := testRunner(t, server)
	r.windowsPreflight = true
	if err := r.deliver(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	if !r.preflightBlocked() || !r.reprobeAfterFailure.Load() {
		t.Fatal("failed handoff did not fence admission")
	}
}

// A canceled background probe may settle after a new admission context is
// supplied. Known stop clears only its barrier, not a capability receipt.
func TestRunnerPreflightCallerCancellationDoesNotPoisonFreshAdmission(t *testing.T) {
	for _, stopped := range []bool{true, false} {
		t.Run(map[bool]string{true: "stopped", false: "unknown"}[stopped], func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { respond(w, nil) }))
			defer server.Close()
			r := testRunner(t, server)
			r.windowsPreflight = true
			started := make(chan struct{})
			calls := 0
			r.preflight = func(ctx context.Context, req agent.Request) agent.ExecutionPreflight {
				calls++
				if calls == 1 {
					close(started)
					<-ctx.Done()
					return agent.ExecutionPreflight{Applicable: true, TreeStopped: stopped}
				}
				return agent.ExecutionPreflight{Applicable: true, Ready: true, TreeStopped: true, Code: "ready"}
			}
			caps := []domain.Capability{{Tool: "codex", Version: "fixture", Available: true}}
			old, cancel := context.WithCancel(t.Context())
			defer cancel()
			r.collectExecutionPreflights(old, caps, true)
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("probe did not start")
			}
			cancel()
			r.preflightWorkers.Wait()
			if got := r.collectExecutionPreflights(t.Context(), caps, true); len(got) != 0 || len(r.preflightCache) != 0 || r.preflightBlocked() == stopped {
				t.Fatal("canceled probe poisoned readiness or lost stop fence", got, r.preflightCache)
			}
			r.collectExecutionPreflights(t.Context(), caps, true)
			r.preflightWorkers.Wait()
			got := r.collectExecutionPreflights(t.Context(), caps, true)
			if stopped {
				if len(got) != 1 || !got[0].Ready || calls != 2 {
					t.Fatal("known-stopped cancellation prevented fresh probe", got, calls)
				}
			} else if len(got) != 0 || calls != 1 || !r.preflightBlocked() {
				t.Fatal("unknown tree allowed fresh probe", got, calls)
			}
		})
	}
}
