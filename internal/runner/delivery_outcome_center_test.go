package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/agent"
	"coordica/internal/domain"
)

// Unlike the transport receipt unit fixture, this uses the actual authenticated
// Center service and handler, real local Git snapshot, negotiated native intent,
// and Center outcome/candidate state. No live model or production repository.
func TestDeliveryOutcomeNativeRunnerCenterIntegration(t *testing.T) {
	for _, tc := range []struct {
		name, hint, taskOutcome string
		holding                 bool
		candidates              int
	}{
		{"partial", `{"outcome":"partial","remaining_items":["implementation","tests"],"diagnostic_code":"incomplete"}`, "partial", true, 0},
		{"delivered-declaration", `{"outcome":"delivered","remaining_items":[],"diagnostic_code":"none"}`, "needs_verification", false, 1},
		{"missing-legacy-hint", "", "needs_verification", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newIntentFixtureWithPolicy(t, false, false, domain.DeliveryOutcomeContractVersion)
			if f.record.Assignment.Run.DeliveryOutcomeVersion != domain.DeliveryOutcomeContractVersion {
				t.Fatal("claim omitted negotiated delivery version")
			}
			f.r.execute = func(_ context.Context, req agent.Request, event func(agent.Event)) (agent.Result, error) {
				schema, err := os.ReadFile(filepath.Join(req.WorkDir, req.OutputSchemaPath))
				if err != nil || !strings.Contains(string(schema), "delivery_outcome") || !strings.Contains(req.Prompt, "BUSINESS outcome") {
					t.Fatalf("missing typed native report contract: %v", err)
				}
				event(agent.Event{Type: "process.started", Data: json.RawMessage(`{"pid":999999}`)})
				if err = os.WriteFile(filepath.Join(req.WorkDir, "test", "greeting.test.mjs"), []byte("// actual synthetic test change"), 0600); err != nil {
					return agent.Result{}, err
				}
				output := `{"version":1,"status":"completed","requested_paths":[],"reason":"","summary":"synthetic work"`
				if tc.hint != "" {
					output += `,"delivery_outcome":` + tc.hint
				}
				return agent.Result{ExitCode: 0, TreeStopped: true, SessionID: "synthetic-session", OutputText: output + "}"}, nil
			}
			f.perform(context.Background())
			snap := f.snapshot(t)
			if len(snap.Tasks) != 1 || len(snap.Runs) != 1 || f.completeCalls != 1 || f.artifactCalls != 1 || len(snap.Candidates) != tc.candidates {
				t.Fatalf("unexpected transport or candidate: %+v, artifacts=%d complete=%d", snap, f.artifactCalls, f.completeCalls)
			}
			run, task := snap.Runs[0], snap.Tasks[0]
			if run.DeliveryOutcome == nil || task.DeliveryOutcome == nil || task.DeliveryOutcome.Outcome != tc.taskOutcome || task.DeliveryOutcome.Holding != tc.holding || task.DeliveryOutcome.SourceRunID != run.ID || task.DeliveryOutcome.OriginalNodeID != run.NodeID || task.DeliveryOutcome.ArtifactState != "accepted" || task.DeliveryOutcome.ArtifactID == "" || task.DeliveryOutcome.Head == run.Base || task.Repairs != 0 || task.Retries != 0 {
				t.Fatalf("business outcome or authority incorrect: run=%+v, task=%+v", run, task)
			}
			if run.DeliveryOutcome.ChangedFiles == nil || *run.DeliveryOutcome.ChangedFiles != 1 || run.DeliveryOutcome.ProcessExitCode == nil || *run.DeliveryOutcome.ProcessExitCode != 0 || run.DeliveryOutcome.ProcessState != "stopped" {
				t.Fatalf("actual diff/process evidence lost: %+v", run.DeliveryOutcome)
			}
			if tc.holding && task.HoldReason == "" {
				t.Fatal("incomplete task automatically resumed")
			}
		})
	}
}

// Technical native blockers retain a fixed authenticated artifact only when
// all actual changes pass the existing complete-input/scope snapshot gate.
// They must never call the legacy /block endpoint (generic Owner decision).
func TestDeliveryOutcomeNativeBlockedPreservesOnlyAuthorizedMaterial(t *testing.T) {
	for _, tc := range []struct {
		name             string
		allowed, outside bool
		artifacts        int
		code             string
	}{
		{"authorized", true, false, 1, "agent_blocked"},
		{"unauthorized", true, true, 0, "scope_violation"},
		{"empty", false, false, 0, "no_change"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newIntentFixtureWithPolicy(t, false, false, domain.DeliveryOutcomeContractVersion)
			f.r.execute = func(_ context.Context, req agent.Request, event func(agent.Event)) (agent.Result, error) {
				event(agent.Event{Type: "process.started", Data: json.RawMessage(`{"pid":999999}`)})
				if tc.allowed {
					if err := os.WriteFile(filepath.Join(req.WorkDir, "test", "greeting.test.mjs"), []byte("// verified authorized work before dependency block"), 0600); err != nil {
						return agent.Result{}, err
					}
				}
				if tc.outside {
					if err := os.WriteFile(filepath.Join(req.WorkDir, "src", "greeting.mjs"), []byte("// unauthorized input"), 0600); err != nil {
						return agent.Result{}, err
					}
				}
				return agent.Result{ExitCode: 0, TreeStopped: true, SessionID: "synthetic-blocked", OutputText: `{"version":1,"status":"blocked","requested_paths":[],"reason":"dependency blocked at private.example:2222","summary":"partial work retained","delivery_outcome":{"outcome":"blocked","remaining_items":["dependency","tests"],"diagnostic_code":"dependency"}}`}, nil
			}
			f.perform(context.Background())
			snap := f.snapshot(t)
			if f.blockCalls != 0 || f.scopeCalls != 0 || f.completeCalls != 1 || f.artifactCalls != tc.artifacts || len(snap.Candidates) != 0 || len(snap.Runs) != 1 || len(snap.Tasks) != 1 {
				t.Fatalf("wrong blocked handoff: block=%d scope=%d complete=%d artifact=%d snapshot=%+v", f.blockCalls, f.scopeCalls, f.completeCalls, f.artifactCalls, snap)
			}
			run, task := snap.Runs[0], snap.Tasks[0]
			if run.State != "stopped" || !run.Quiescent || task.HoldReason != "delivery_blocked" || task.DeliveryOutcome == nil || !task.DeliveryOutcome.Holding || task.DeliveryOutcome.Outcome != "blocked" || task.DeliveryOutcome.OriginalNodeID != run.NodeID || task.DeliveryOutcome.SourceRunID != run.ID || run.DeliveryOutcome == nil || run.DeliveryOutcome.DiagnosticCode != tc.code || task.Repairs != 0 || task.Retries != 0 {
				t.Fatalf("technical blocker not held on original node: run=%+v task=%+v", run, task)
			}
			raw, _ := json.Marshal(run.DeliveryOutcome)
			if strings.Contains(string(raw), "private.example") || strings.Contains(run.Detail, "private.example") {
				t.Fatal("private blocked diagnosis leaked")
			}
			head, err := f.r.git.Head(context.Background(), f.record.WorkDir)
			if err != nil {
				t.Fatal(err)
			}
			if tc.artifacts == 1 {
				if task.DeliveryOutcome.ArtifactState != "accepted" || task.DeliveryOutcome.ArtifactID == "" || task.DeliveryOutcome.Head != head.String() || head == f.base || run.DeliveryOutcome.ChangedFiles == nil || *run.DeliveryOutcome.ChangedFiles != 1 || run.DeliveryOutcome.ArtifactState != "uploaded" {
					t.Fatalf("authorized blocked snapshot not retained: run=%+v task=%+v", run, task)
				}
			} else if task.DeliveryOutcome.ArtifactID != "" || task.DeliveryOutcome.ArtifactState == "accepted" || head != f.base {
				t.Fatalf("unverified or forbidden changes committed/uploaded: run=%+v task=%+v", run, task)
			}
			if tc.allowed {
				if b, err := os.ReadFile(filepath.Join(f.record.WorkDir, "test", "greeting.test.mjs")); err != nil || !strings.Contains(string(b), "verified authorized work") {
					t.Fatalf("original local work unexpectedly lost: %v", err)
				}
			}
		})
	}
}
