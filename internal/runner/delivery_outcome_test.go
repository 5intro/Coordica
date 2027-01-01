package runner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"coordica/internal/agent"
	"coordica/internal/domain"
)

func TestDeliveryOutcomeRunnerSeparatesExitArtifactAndBusiness(t *testing.T) {
	for _, test := range []struct {
		name, text, outcome, artifact, code, typ string
		change                                   bool
		failure                                  error
	}{
		{"reported-delivered", `{"delivery_outcome":{"outcome":"delivered","remaining_items":[],"diagnostic_code":"none"}}`, "delivered", "uploaded", "agent_reported_delivered", "", true, nil},
		{"reported-partial", `{"delivery_outcome":{"outcome":"partial","remaining_items":["tests","implementation"],"diagnostic_code":"incomplete"}}`, "partial", "uploaded", "explicit_partial", "", true, nil},
		{"reported-blocked", `{"delivery_outcome":{"outcome":"blocked","remaining_items":["environment"],"diagnostic_code":"environment"}}`, "blocked", "uploaded", "agent_blocked", "", true, nil},
		{"prose-is-not-proof", "Everything completed, all tests pass", "needs_verification", "uploaded", "agent_report_missing", "", true, nil},
		{"tainted-advisory", `{"delivery_outcome":{"outcome":"delivered","remaining_items":["https://private.example/secret-token"],"diagnostic_code":"none"}}`, "needs_verification", "uploaded", "agent_report_missing", "", true, nil},
		{"typed-document", `{"delivery_outcome":{"outcome":"delivered","remaining_items":[],"diagnostic_code":"none"}}`, "delivered", "uploaded", "agent_reported_delivered", "document", true, nil},
		{"no-change", `{"delivery_outcome":{"outcome":"delivered","remaining_items":[],"diagnostic_code":"none"}}`, "blocked", "none", "no_change", "", false, nil},
		{"workdir-timeout", `read timeout at C:\private\secret-token`, "blocked", "none", "execution_timeout", "", false, context.DeadlineExceeded},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			_, input, base := intentRepository(t, t.TempDir(), false)
			var receipt domain.CompleteRequest
			var uploads int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				switch {
				case strings.HasSuffix(req.URL.Path, "input.bundle"):
					http.ServeFile(w, req, input)
				case req.Method == http.MethodGet && req.URL.Path == "/api/v1/runs/run_test":
					respond(w, domain.Run{ID: "run_test", NodeID: "node_test", Generation: 7, Base: base.String()})
				case strings.HasSuffix(req.URL.Path, "artifacts"):
					body, err := io.ReadAll(req.Body)
					if err != nil {
						t.Error(err)
					}
					uploads++
					respond(w, artifactTestReceipt(body))
				case strings.HasSuffix(req.URL.Path, "complete"):
					if err := json.NewDecoder(req.Body).Decode(&receipt); err != nil {
						t.Error(err)
					}
					respond(w, domain.Run{ID: "run_test", Generation: 7, Quiescent: receipt.Quiescent, State: receipt.Status})
				default:
					t.Errorf("unexpected request %s", req.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			r := testRunner(t, server)
			r.execute = func(ctx context.Context, req agent.Request, event func(agent.Event)) (agent.Result, error) {
				if !strings.Contains(req.Prompt, "BUSINESS outcome") || req.OutputSchemaPath == "" {
					t.Error("negotiated structured outcome schema not passed to Agent")
				}
				schema, err := os.ReadFile(filepath.Join(req.WorkDir, req.OutputSchemaPath))
				if err != nil || !strings.Contains(string(schema), "delivery_outcome") {
					t.Errorf("outcome schema missing: %v", err)
				}
				event(agent.Event{Type: "process.started", Data: json.RawMessage(`{"pid":999999}`)})
				if test.change {
					if err := os.WriteFile(filepath.Join(req.WorkDir, "src", "greeting.mjs"), []byte("synthetic change"), 0600); err != nil {
						return agent.Result{}, err
					}
				}
				return agent.Result{ExitCode: 0, TreeStopped: true, OutputText: test.text}, test.failure
			}
			now := time.Now()
			assignment := domain.Assignment{Run: domain.Run{ID: "run_test", NodeID: "node_test", Generation: 7, Kind: "implement", Tool: "codex", Base: base.String(), LeaseUntil: now.Add(time.Minute), Deadline: now.Add(time.Minute), DeliveryOutcomeVersion: domain.DeliveryOutcomeContractVersion}, Task: domain.Task{Title: "fixture", Description: "test", Acceptance: "valid result", AllowedPaths: []string{"src/**"}, ArtifactType: test.typ}, InputURL: "/api/v1/runs/run_test/input.bundle"}
			record := spool{Assignment: assignment, Key: "outcome-test", StartedAt: now, WorkDir: filepath.Join(r.config.DataDir, "runs", "worker", "workspace")}
			if err := writePrivateJSON(r.spoolPath(assignment.Run.ID), record); err != nil {
				t.Fatal(err)
			}
			r.perform(ctx, record, responseClock{Server: now, Sent: now, Received: now})
			out := receipt.DeliveryOutcome
			if out == nil || out.Outcome != test.outcome || out.ArtifactState != test.artifact || out.DiagnosticCode != test.code || out.ProcessState != "stopped" || out.ProcessExitCode == nil || *out.ProcessExitCode != 0 {
				t.Fatalf("receipt=%+v outcome=%+v", receipt, out)
			}
			if out.Outcome == "delivered" && len(out.RemainingItems) != 0 {
				t.Fatalf("a declared delivered result cannot have remaining business items: %+v", out)
			}
			if out.Outcome == "partial" && (len(out.RemainingItems) != 2 || out.RemainingItems[0] != "tests" || out.RemainingItems[1] != "implementation") {
				t.Fatalf("structured remaining categories lost: %+v", out)
			}
			if test.change {
				if receipt.Status != "succeeded" || uploads != 1 || receipt.ArtifactID == "" || out.ChangedFiles == nil || *out.ChangedFiles != 1 {
					t.Fatalf("independent artifact evidence missing: receipt=%+v outcome=%+v", receipt, out)
				}
			} else if uploads != 0 || receipt.ArtifactID != "" || receipt.Status == "succeeded" {
				t.Fatalf("no material incorrectly promoted: %+v", receipt)
			}
			if test.failure != nil && receipt.Status != "stopped" {
				t.Fatal("timeout not stopped")
			}
			b, _ := json.Marshal(out)
			for _, s := range []string{"secret-token", "private.example", "C:\\\\private", "fixture", "synthetic change"} {
				if strings.Contains(string(b), s) || strings.Contains(receipt.Detail, "secret-token") {
					t.Fatalf("private input in exported outcome or detail: %s", b)
				}
			}
		})
	}
}

func TestDeliveryOutcomeNativeEnvelopePreservesStrictIntent(t *testing.T) {
	legacy := `{"version":1,"status":"scope_requested","requested_paths":["tests/x.test.js"],"reason":"needed test","summary":"waiting"}`
	intent, hint, err := parseNativeDeliveryHint(legacy)
	if err != nil || hint != nil || intent.Status != "scope_requested" {
		t.Fatal(intent, hint, err)
	}
	with := strings.TrimSuffix(legacy, "}") + `,"delivery_outcome":{"outcome":"partial","remaining_items":["tests"],"diagnostic_code":"scope"}}`
	intent, hint, err = parseNativeDeliveryHint(with)
	if err != nil || hint == nil || hint.Outcome != "partial" || intent.Status != "scope_requested" {
		t.Fatal(intent, hint, err)
	}
	duplicate := strings.TrimSuffix(with, "}") + `,"delivery_outcome":{"outcome":"delivered","remaining_items":[],"diagnostic_code":"none"}}`
	if _, _, err = parseNativeDeliveryHint(duplicate); err == nil {
		t.Fatal("duplicate advisory fields accepted")
	}
	if _, _, err = parseNativeDeliveryHint(strings.Replace(with, "scope_requested", "completed", 1)); err == nil {
		t.Fatal("advisory result broadened native intent")
	}
}

func TestDeliveryOutcomeNegotiatesFromLegacyCompatiblePresence(t *testing.T) {
	var advertised string
	var claims []domain.ClaimRequest
	var presences []domain.ClaimRequest
	caps := []domain.Capability{{Tool: "codex", Available: true, Structured: true, Cancel: true}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var in domain.ClaimRequest
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		switch req.URL.Path {
		case "/api/v1/runner/presence":
			if in.FixedHandoffVersion != domain.FixedHandoffVersion || in.ExecutionIntentVersion != domain.ExecutionIntentVersion {
				t.Errorf("presence regressed legacy fields: %+v", in)
			}
			presences = append(presences, in)
			if advertised == "" && in.DeliveryOutcomeVersion > 0 {
				w.WriteHeader(400)
				respond(w, domain.Problem{Code: "invalid_input", Message: `无效JSON: json: unknown field "delivery_outcome_version"`})
				return
			}
			_, _ = io.WriteString(w, advertised)
		case "/api/v1/runner/claim":
			claims = append(claims, in)
			respond(w, nil)
		default:
			t.Error(req.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	r := testRunner(t, server)
	ctx := context.Background()
	advertised = "null"
	if err := r.presence(ctx, caps); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.claim(ctx, caps); err != nil {
		t.Fatal(err)
	}
	advertised = `{"delivery_outcome_version":1}`
	if err := r.presence(ctx, caps); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.claim(ctx, caps); err != nil {
		t.Fatal(err)
	} // durable legacy remains exact
	if err := os.Remove(filepath.Join(r.config.DataDir, "claim.json")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.claim(ctx, caps); err != nil {
		t.Fatal(err)
	}
	advertised = ""
	if err := r.presence(ctx, caps); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.claim(ctx, caps); err != nil {
		t.Fatal(err)
	} // durable negotiated claim stays exact
	if err := os.Remove(filepath.Join(r.config.DataDir, "claim.json")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.claim(ctx, caps); err != nil {
		t.Fatal(err)
	}
	if len(claims) != 5 || claims[0].DeliveryOutcomeVersion != 0 || claims[1].DeliveryOutcomeVersion != 0 || claims[2].DeliveryOutcomeVersion != 1 || claims[3].DeliveryOutcomeVersion != 1 || claims[4].DeliveryOutcomeVersion != 0 {
		t.Fatalf("negotiation or durable claim changed: %+v", claims)
	}
	if len(presences) != 5 {
		t.Fatalf("expected legacy probe, two-step v1 presence, downgrade probe and compatible presence: %+v", presences)
	}
	// same full payload across the negotiated presence and fresh claim is
	// required by the Windows preflight mutation digest fence.
	before, _ := json.Marshal(presences[2])
	after, _ := json.Marshal(claims[2])
	if string(before) != string(after) {
		t.Fatalf("Windows presence and claim digest differ: %s / %s", before, after)
	}
	before, _ = json.Marshal(presences[4])
	after, _ = json.Marshal(claims[4])
	if string(before) != string(after) {
		t.Fatalf("legacy presence and claim digest differ: %s / %s", before, after)
	}
}
