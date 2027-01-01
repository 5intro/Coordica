package runner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/selfupdate"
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

func TestLegacyPresenceRejectsNewDSHMetadataWithoutClaimDowngrade(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/api/v1/runner/presence" {
			t.Error("unexpected claim downgrade")
			return
		}
		var in domain.ClaimRequest
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		for _, c := range in.Capabilities {
			if c.Tool == "dsh" && (c.Available || c.Structured || c.DiscoveryCode != "" || c.ExecutableSource != "") {
				t.Error("new DSH metadata leaked to legacy presence")
			}
		}
		respond(w, nil)
	}))
	defer server.Close()
	r := testRunner(t, server)
	for _, field := range []string{"executable_source", "discovery_code"} {
		failure := &apiError{Status: 400, Problem: domain.Problem{Code: "invalid_input", Message: `无效JSON: json: unknown field "` + field + `"`}}
		err := r.legacyPresence(t.Context(), []domain.Capability{{Tool: "dsh", Available: true, Structured: true, ExecutableSource: "desktop", DiscoveryCode: "ready"}}, failure)
		if err == nil || errors.Is(err, failure) {
			t.Fatal("legacy presence was not recognized as diagnostic only", err)
		}
	}
}

func TestLegacyPresenceDiagnosticNamesRejectedFieldAndVerifiedVersion(t *testing.T) {
	for _, tc := range []struct{ field, minimum string }{
		{"fixed_handoff_version", "v0.2.6-p3.2"}, {"scope_continuation_version", "v0.2.6-p3"},
		{"execution_preflight_version", "v0.2.6-p3"}, {"execution_preflights", "v0.2.6-p3"},
		{"executable_source", "v0.2.6-p3"}, {"discovery_code", "v0.2.6-p3"}, {"node_center_merge_version", "v0.2.6-p3"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			detail := legacyPresenceDiagnostic("无效JSON: json: unknown field \""+tc.field+"\"", selfupdate.Build{Tag: "v0.2.6-p3.3"})
			for _, want := range []string{tc.field, "Runner v0.2.6-p3.3", "Center 实际版本未核实", "已核实 " + tc.minimum, "先更新 Center", "无需重新配对", "不允许领取"} {
				if !strings.Contains(detail, want) {
					t.Fatalf("missing %q in %q", want, detail)
				}
			}
		})
	}
}

func TestLegacyPresenceFixedHandoffReleaseMatrix(t *testing.T) {
	for _, version := range []string{"v0.2.6-p3", "v0.2.6-p3.1", "v0.2.6-p3.2"} {
		t.Run(version, func(t *testing.T) {
			current := version == "v0.2.6-p3.2"
			var calls, fallbacks int
			var observedAuth string
			receipts := []domain.ExecutionPreflightReceipt{
				{Tool: "codex", Role: "implement", Code: "ready", Ready: true, IsolationRead: true, IsolationWrite: true},
				{Tool: "codex", Role: "review", Code: "ready", Ready: true, IsolationRead: true, IsolationReadOnly: true},
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				calls++
				if req.URL.Path != "/api/v1/runner/presence" {
					t.Error("unexpected non-presence call")
					return
				}
				if observedAuth == "" {
					observedAuth = req.Header.Get("Authorization")
				}
				if req.Header.Get("Authorization") != observedAuth {
					t.Error("pairing identity changed")
				}
				var in domain.ClaimRequest
				if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
					t.Error(err)
					return
				}
				if in.FixedHandoffVersion != 0 && !current {
					w.WriteHeader(400)
					respond(w, domain.Problem{Code: "invalid_input", Message: `无效JSON: json: unknown field "fixed_handoff_version"`})
					return
				}
				if in.FixedHandoffVersion == 0 {
					fallbacks++
					if len(in.Capabilities) != 1 || in.Capabilities[0].Available ||
						!strings.Contains(in.Capabilities[0].Detail, "fixed_handoff_version") ||
						!strings.Contains(in.Capabilities[0].Detail, "v0.2.6-p3.2") {
						t.Error("legacy presence did not retain precise safe diagnostic")
					}
				} else if !in.Capabilities[0].Available || in.ExecutionPreflightVersion != domain.ExecutionPreflightVersion || !reflect.DeepEqual(in.ExecutionPreflights, receipts) {
					t.Error("full capability and exact preflight receipts not restored")
				}
				respond(w, nil)
			}))
			defer server.Close()
			r := testRunner(t, server)
			r.windowsPreflight = true
			r.preflightReceipts = receipts
			caps := []domain.Capability{{Tool: "codex", Installed: true, Version: "fixture", Available: true, Structured: true}}
			err := r.presence(t.Context(), caps)
			if version == "v0.2.6-p3.2" {
				if err != nil || calls != 1 || fallbacks != 0 {
					t.Fatal("compatible center rejected", err, calls, fallbacks)
				}
				return
			}
			if err == nil || calls != 2 || fallbacks != 1 {
				t.Fatal("legacy presence did not block", err, calls, fallbacks)
			}
			current = true
			if err = r.presence(t.Context(), caps); err != nil || calls != 3 || fallbacks != 1 {
				t.Fatal("full protocol not recovered on original runner", err, calls, fallbacks)
			}
		})
	}
}
