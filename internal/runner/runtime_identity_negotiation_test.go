package runner

import (
	"context"
	"coordica/internal/domain"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestRuntimeIdentityNegotiationIsIndependentOfLegacyPresenceAndClaim(t *testing.T) {
	var advertise atomic.Bool
	var diagnostic atomic.Bool
	var history atomic.Bool
	var reject atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/runner/presence" {
			t.Errorf("unexpected request: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if advertise.Load() {
			w.Header().Set(domain.RuntimeIdentityHeader, "1")
		}
		if history.Load() {
			w.Header().Set(domain.FormalHistoryHeader, "1")
		}
		if diagnostic.Load() {
			w.Header().Set(domain.CodexDiagnosticsHeader, "1")
		}
		if reject.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		// Legacy body is unchanged; the optional header alone advertises telemetry.
		_, _ = w.Write([]byte(`{"delivery_outcome_version":1}`))
	}))
	defer s.Close()
	r := testRunner(t, s)
	caps := []domain.Capability{{Tool: "codex", Available: true, Structured: true, Cancel: true}}
	if err := r.presence(context.Background(), caps); err != nil || r.runtimeIdentitySupported.Load() {
		t.Fatal(err)
	}
	advertise.Store(true)
	if err := r.presence(context.Background(), caps); err != nil || !r.runtimeIdentitySupported.Load() || !r.deliveryOutcomeSupported.Load() {
		t.Fatal(err)
	}
	if r.codexDiagnosticsSupported.Load() || r.formalHistorySupported.Load() {
		t.Fatal("legacy runtime header must not enable new telemetry")
	}
	diagnostic.Store(true)
	history.Store(true)
	if err := r.presence(context.Background(), caps); err != nil || !r.codexDiagnosticsSupported.Load() || !r.formalHistorySupported.Load() {
		t.Fatal(err)
	}
	advertise.Store(false)
	if err := r.presence(context.Background(), caps); err != nil || r.runtimeIdentitySupported.Load() || r.codexDiagnosticsSupported.Load() || r.formalHistorySupported.Load() {
		t.Fatal(err)
	}
	advertise.Store(true)
	reject.Store(true)
	if err := r.presence(context.Background(), caps); err == nil || r.runtimeIdentitySupported.Load() {
		t.Fatal(err)
	}
}
