package runner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"coordica/internal/domain"
)

func TestPresenceLegacyCenterDoesNotAdmitWork(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var beats, claims atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var in domain.ClaimRequest
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		if req.URL.Path != "/api/v1/runner/presence" {
			claims.Add(1)
			cancel()
			return
		}
		if in.ScopeContinuationVersion != 0 {
			w.WriteHeader(400)
			respond(w, domain.Problem{Code: "invalid_input", Message: `无效JSON: json: unknown field "scope_continuation_version"`})
			return
		}
		if in.ExecutionPreflightVersion != 0 || len(in.ExecutionPreflights) > 0 || req.Header.Get("Idempotency-Key") != "" ||
			len(in.Capabilities) == 0 || in.NodeDeliveryRepository != "" {
			t.Error("unexpected legacy telemetry")
		}
		for _, cap := range in.Capabilities {
			if cap.Available {
				t.Error("legacy presence advertised execution")
			}
		}
		if beats.Add(1) == 2 {
			cancel()
		}
		respond(w, nil)
	}))
	defer server.Close()
	r := testRunner(t, server)
	r.windowsPreflight = true
	r.config.PollInterval = 10 * time.Millisecond
	if err := r.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.config.DataDir, "claim.json")); !errors.Is(err, os.ErrNotExist) || beats.Load() != 2 || claims.Load() != 0 {
		t.Fatalf("legacy beats=%d unexpected calls=%d", beats.Load(), claims.Load())
	}
}

func TestPresenceLegacyRetryRejectsUnrelatedErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("unexpected downgrade", r.URL.Path)
	}))
	defer server.Close()
	r := testRunner(t, server)
	for _, err := range []error{
		&apiError{Status: 403, Problem: domain.Problem{Code: "forbidden"}},
		&apiError{Status: 400, Problem: domain.Problem{Code: "invalid_input", Message: `无效JSON: json: unknown field "other"`}},
		context.DeadlineExceeded,
	} {
		if !errors.Is(r.legacyPresence(t.Context(), nil, err), err) {
			t.Fatal("replaced original error")
		}
	}
}
