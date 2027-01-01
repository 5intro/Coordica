package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"coordica/internal/agent"
	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/process"
	"coordica/internal/store"
)

type intentTransport func(*http.Request) (*http.Response, error)

func (f intentTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type intentLeader func() domain.LeaderResult

func (f intentLeader) Execute(context.Context, string, string, func(int) error) (app.PlanningOutcome, error) {
	b, err := json.Marshal(f())
	return app.PlanningOutcome{Output: string(b), TreeStopped: true, ElapsedSeconds: 1}, err
}

type intentFixture struct {
	r                                                    *Runner
	s                                                    *app.Service
	owner, node                                          app.Actor
	w                                                    *app.PlanningWorker
	record                                               spool
	base                                                 gitops.OID
	inputBundle, dbPath                                  string
	scopeCalls, blockCalls, completeCalls, artifactCalls int
	scopeBodies, scopeKeys, scopeReplies                 []string
	lostScopeACK, rejectScope                            bool
}

// Runs the real Runner and authenticated HTTP application boundary without a
// listening socket. Native execution is a protocol fixture, not a live-model
// claim. Real private Git inputs still exercise the snapshot/scope checks.
func newIntentFixture(t *testing.T) *intentFixture {
	return newIntentFixtureWithRemote(t, false)
}

func (f *intentFixture) snapshot(t *testing.T) domain.Snapshot {
	t.Helper()
	snap, err := f.s.Snapshot(context.Background(), f.owner)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func scopeIntentText() string {
	return `{"version":1,"status":"scope_requested","requested_paths":["src/greeting.mjs"],"reason":"Existing task needs the greeting implementation","summary":"Stopped before any edits"}`
}

func TestAssignedExecutionOptionsReachAdapterWithoutReadingMutableNodeSettings(t *testing.T) {
	f := newIntentFixture(t)
	f.record.Assignment.Run.Model = "gpt-6-astra"
	f.record.Assignment.Run.ReasoningEffort = "ultra"
	called := false
	f.r.execute = func(_ context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
		called = true
		if req.Model != "gpt-6-astra" || req.ReasoningEffort != "ultra" {
			t.Fatalf("assigned settings lost: %+v", req)
		}
		return agent.Result{ExitCode: 0, TreeStopped: true, OutputText: scopeIntentText(), SessionID: "native-fixture"}, nil
	}
	f.perform(context.Background())
	if !called {
		t.Fatal("execution adapter not reached")
	}
}

func (f *intentFixture) perform(ctx context.Context) {
	now := time.Now()
	f.r.perform(ctx, f.record, responseClock{Server: now, Sent: now, Received: now})
}

func TestNativeScopeIntentRequiresOwnerAndResumesOriginalNodeWithPreservedWork(t *testing.T) {
	f := newIntentFixtureWithRemote(t, true)
	ctx := context.Background()
	f.r.execute = func(_ context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
		if req.OutputSchemaPath != filepath.Join("..", "execution.schema.json") {
			t.Fatalf("expected the schema beside the run workspace, got %q", req.OutputSchemaPath)
		}
		b, err := os.ReadFile(filepath.Join(req.WorkDir, req.OutputSchemaPath))
		if err != nil || !bytes.Equal(b, executionOutputSchema) || !strings.Contains(req.Prompt, nativeIntentPrompt) || strings.Contains(req.Prompt, f.r.config.Token) {
			t.Fatal("native schema/prompt boundary lost", err)
		}
		if err := os.WriteFile(filepath.Join(req.WorkDir, "test/greeting.test.mjs"), []byte("// preserved regression test\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return agent.Result{ExitCode: 0, TreeStopped: true, OutputText: scopeIntentText(), SessionID: "native-fixture"}, nil
	}
	f.perform(context.Background())
	snap := f.snapshot(t)
	if f.scopeCalls != 1 || f.completeCalls != 1 || f.artifactCalls != 0 || len(snap.ScopeRequests) != 1 || len(snap.Candidates) != 0 {
		t.Fatal("scope did not reach exact stopped handoff", snap, f.scopeCalls)
	}
	run, task, scope := snap.Runs[0], snap.Tasks[0], snap.ScopeRequests[0]
	if run.State != "stopped" || !run.Quiescent || task.HoldReason != "scope_requested" || task.Repairs != 0 || task.Retries != 0 || task.UsedSeconds < 3 || !reflect.DeepEqual(task.AllowedPaths, []string{"test/**"}) {
		t.Fatal("intent conferred authority/refunded spend/consumed repair", run, task)
	}
	var req domain.RunScopeRequest
	if err := json.Unmarshal([]byte(f.scopeBodies[0]), &req); err != nil || req.Generation != f.record.Assignment.Run.Generation || !reflect.DeepEqual(req.Paths, []string{"src/greeting.mjs"}) || f.scopeKeys[0] != intentKey(f.record.Assignment.Run) {
		t.Fatal("request generation/path/key mismatch", req, err)
	}
	head, err := f.r.git.Head(context.Background(), f.record.WorkDir)
	if err != nil || head != f.base {
		t.Fatal("scope intent committed private changes", err)
	}
	if _, err = os.Stat(filepath.Join(filepath.Dir(f.record.WorkDir), "result.bundle")); !os.IsNotExist(err) {
		t.Fatal("scope intent created material", err)
	}
	f.w.Executor = intentLeader(func() domain.LeaderResult {
		return domain.LeaderResult{Reply: "Extend original task", Ready: true, MissingItems: []string{}, Clarifications: []string{}, MajorDecisions: []domain.MajorDecisionProposal{}, Tasks: []domain.TaskProposal{}, Scopes: []domain.ScopeProposal{{TaskID: task.ID, ExpectedVersion: task.Version, Paths: append(append([]string{}, task.AllowedPaths...), scope.Paths...), Reason: scope.Reason}}}
	})
	if err = f.w.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	awaiting := f.snapshot(t)
	if len(awaiting.Tasks) != 1 || len(awaiting.ScopeRequests) != 1 || awaiting.Tasks[0].ID != task.ID || awaiting.Tasks[0].State != "executing" || awaiting.Tasks[0].HoldReason != "scope_requested" ||
		awaiting.Tasks[0].UsedSeconds != task.UsedSeconds || awaiting.Tasks[0].Repairs != task.Repairs || awaiting.Tasks[0].Retries != task.Retries ||
		awaiting.ScopeRequests[0].State != "awaiting_owner" || awaiting.ScopeRequests[0].ID != scope.ID || !reflect.DeepEqual(awaiting.ScopeRequests[0].ProposedPaths, []string{"test/**", "src/greeting.mjs"}) || awaiting.Tasks[0].AuthorizationVersion != task.AuthorizationVersion ||
		!reflect.DeepEqual(awaiting.Tasks[0].AllowedPaths, task.AllowedPaths) {
		t.Fatal("Leader proposal automatically expanded scope", awaiting)
	}
	proposal := awaiting.ScopeRequests[0]
	held := awaiting.Tasks[0]
	if req.Preservation == nil || req.Preservation.State != "preserved" || len(req.Preservation.Changes) != 1 ||
		req.Preservation.Changes[0].Path != "test/greeting.test.mjs" || proposal.Preservation == nil ||
		!reflect.DeepEqual(proposal.Preservation, req.Preservation) || !reflect.DeepEqual(awaiting.Runs[0].ScopePreservation, req.Preservation) {
		t.Fatal("original stopped preservation receipt lost", proposal, req)
	}
	claimReq := domain.ClaimRequest{ScopeContinuationVersion: 1, ProgressVersion: domain.ProgressVersion, AssignmentContextVersion: domain.AssignmentContextVersion,
		ExecutionIntentVersion: domain.ExecutionIntentVersion, Capabilities: []domain.Capability{{Tool: "codex", Available: true, Structured: true, Review: true, Cancel: true}}}
	if raw, err := f.s.Claim(ctx, f.node, "before-owner", claimReq, f.base.String()); err != nil || string(raw) != "null" {
		t.Fatal("scope claimed before Owner approval", string(raw), err)
	}
	integration := &app.Integrator{Service: f.s, Git: f.r.git}
	resolution := domain.ScopeResolutionRequest{ExpectedVersion: proposal.Version, ExpectedTaskVersion: held.Version, Action: "approve", Reason: "Owner verified original work and exact additional source path"}
	if _, err = integration.ResolveScopeRequest(ctx, f.node, "forged-owner", proposal.ID, resolution); err == nil {
		t.Fatal("Runner granted its own scope")
	}
	if _, err = integration.ResolveScopeRequest(ctx, f.owner, "owner-approval", proposal.ID, resolution); err != nil {
		t.Fatal("explicit Owner approval failed", err)
	}
	after := f.snapshot(t)
	continued := after.Tasks[0]
	if len(after.Tasks) != 1 || continued.ID != task.ID || continued.State != "ready" || continued.UsedSeconds != task.UsedSeconds || continued.Repairs != task.Repairs || continued.Retries != task.Retries ||
		after.ScopeRequests[0].State != "consumed" || continued.AuthorizationVersion != task.AuthorizationVersion+1 || !reflect.DeepEqual(continued.AllowedPaths, []string{"test/**", "src/greeting.mjs"}) || continued.ScopeContinuation == nil {
		t.Fatal("Owner approval did not preserve original task and accounting", after)
	}
	// Legacy and a different authenticated node cannot accidentally take a
	// preserved continuation and run it from scratch.
	legacy := claimReq
	legacy.ScopeContinuationVersion = 0
	if raw, err := f.s.Claim(ctx, f.node, "legacy-continuation", legacy, f.base.String()); err != nil || string(raw) != "null" {
		t.Fatal("legacy Runner received continuation", string(raw), err)
	}
	otherPair, err := f.s.CreatePairing(ctx, f.owner, "other-pair", "same role")
	pair := decodeIntent[map[string]string](t, otherPair, err)
	otherRegistration, err := f.s.Register(ctx, domain.RegisterRequest{Code: pair["code"], Name: "same role", Platform: "test", Capacity: 1})
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.s.Authenticate(ctx, otherRegistration.Token)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := f.s.Claim(ctx, other, "other-continuation", claimReq, f.base.String()); err != nil || string(raw) != "null" {
		t.Fatal("wrong node received continuation", string(raw), err)
	}
	raw, err := integration.Claim(ctx, f.node, "original-node-continuation", claimReq)
	resumed := decodeIntent[*domain.Assignment](t, raw, err)
	if resumed == nil || resumed.Run.ID == run.ID || resumed.Run.Generation <= run.Generation || resumed.Run.NodeID != run.NodeID || resumed.Run.Base != run.Base ||
		resumed.Run.AuthorizationVersion != continued.AuthorizationVersion || resumed.ScopeContinuation == nil || resumed.ScopeContinuation.OriginalRunID != run.ID ||
		!reflect.DeepEqual(resumed.ScopeContinuation.Preservation, req.Preservation) {
		t.Fatal("wrong continued assignment", resumed)
	}
	bundle, err := integration.InputBundle(ctx, resumed.Run)
	if err != nil {
		t.Fatal(err)
	}
	f.record = spool{ScopeHandoffVersion: 1, Assignment: *resumed, Key: "resumed-native-complete", StartedAt: time.Now(), WorkDir: AssignmentWorkspace(f.r.config.DataDir, resumed.Run.ID)}
	if err = writePrivateJSON(f.r.spoolPath(resumed.Run.ID), f.record); err != nil {
		t.Fatal(err)
	}
	f.r.http.Transport = intentHTTPTransport(t, f, bundle, resumed.Run.ID)
	called := false
	f.r.execute = func(_ context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
		called = true
		got, err := os.ReadFile(filepath.Join(req.WorkDir, "test/greeting.test.mjs"))
		if err != nil || string(got) != "// preserved regression test\n" {
			t.Fatal("resumed agent did not receive preserved actual work", err, string(got))
		}
		if !strings.Contains(req.Prompt, "original approved scope preservation has been restored") {
			t.Fatal("resumed prompt did not identify prior work")
		}
		if err = os.WriteFile(filepath.Join(req.WorkDir, "src/greeting.mjs"), []byte("export const greeting = () => 'Hello again';\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return agent.Result{TreeStopped: true, OutputText: `{"version":1,"status":"completed","requested_paths":[],"reason":"","summary":"Continuation finished"}`}, nil
	}
	f.perform(ctx)
	final := f.snapshot(t)
	if !called || f.artifactCalls != 1 || len(final.Candidates) != 1 || final.Candidates[0].SourceRunID != resumed.Run.ID {
		t.Fatal("actual continuation did not produce one authorized candidate", final)
	}
	resumedHead, err := f.r.git.Head(ctx, f.record.WorkDir)
	if err != nil || resumedHead == f.base {
		t.Fatal("continuation Git head absent", err)
	}
	changes, err := f.r.git.DiffPaths(ctx, f.record.WorkDir, f.base, resumedHead)
	if err != nil {
		t.Fatal(err)
	}
	gotPaths := map[string]bool{}
	for _, change := range changes {
		for _, name := range change.Paths() {
			gotPaths[name] = true
		}
	}
	if len(gotPaths) != 2 || !gotPaths["test/greeting.test.mjs"] || !gotPaths["src/greeting.mjs"] {
		t.Fatal("resumed candidate missed preserved or new authorized diff", gotPaths)
	}
}

func TestNativeScopeLostReceiptReplaysBeforeCompleteAfterRestart(t *testing.T) {
	f := newIntentFixture(t)
	f.lostScopeACK = true
	f.r.execute = func(context.Context, agent.Request, func(agent.Event)) (agent.Result, error) {
		return agent.Result{TreeStopped: true, OutputText: scopeIntentText()}, nil
	}
	f.perform(context.Background())
	if f.scopeCalls != 2 || f.completeCalls != 0 || len(f.snapshot(t).ScopeRequests) != 1 {
		t.Fatal("uncertain receipt bypassed ordering or duplicated request")
	}
	var pending spool
	if err := readJSON(f.r.spoolPath(f.record.Assignment.Run.ID), &pending); err != nil || pending.Request != nil || pending.Intent == nil || pending.Intent.Attempts != 2 {
		t.Fatal("pending exact receipt not persisted", err)
	}
	f.lostScopeACK = false
	if err := f.r.recoverRecords(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.scopeCalls != 3 || f.completeCalls != 1 || f.artifactCalls != 0 {
		t.Fatal("restart did not settle receipt before stop")
	}
	for i := 1; i < len(f.scopeBodies); i++ {
		if f.scopeBodies[i] != f.scopeBodies[0] || f.scopeKeys[i] != f.scopeKeys[0] || f.scopeReplies[i] != f.scopeReplies[0] {
			t.Fatal("uncertain replay changed body/key/receipt")
		}
	}
	if snap := f.snapshot(t); !snap.Runs[0].Quiescent || snap.Tasks[0].Repairs != 0 || snap.Tasks[0].Retries != 0 {
		t.Fatal("receipt replay changed accounting", snap)
	}
}

func TestNativeIntentCannotDiscoverOrGrantScopeFromUnsafeResults(t *testing.T) {
	for _, test := range []struct {
		name, output, change         string
		quiet, cancel, expire, stale bool
		exit                         int
	}{
		{name: "prose", output: "Need src/greeting.mjs; stopped", quiet: true},
		{name: "unknown field", output: strings.Replace(scopeIntentText(), `"version":1`, `"version":1,"approved":true`, 1), quiet: true},
		{name: "null path", output: strings.Replace(scopeIntentText(), `["src/greeting.mjs"]`, `[null]`, 1), quiet: true},
		{name: "trailing prose", output: scopeIntentText() + " all done", quiet: true},
		{name: "unknown tree", output: scopeIntentText()},
		{name: "unknown tree without identity", output: scopeIntentText()},
		{name: "cancelled caller", output: scopeIntentText(), quiet: true, cancel: true},
		{name: "expired center lease", output: scopeIntentText(), quiet: true, expire: true},
		{name: "stale current generation", output: scopeIntentText(), quiet: true, stale: true},
		{name: "unauthorized edits", output: scopeIntentText(), quiet: true, change: "src/greeting.mjs"},
		{name: "ignored edits", output: scopeIntentText(), quiet: true, change: "cache/ignored.mjs"},
		{name: "failed native exit", output: scopeIntentText(), quiet: true, exit: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newIntentFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f.r.execute = func(_ context.Context, req agent.Request, onEvent func(agent.Event)) (agent.Result, error) {
				if !test.quiet && test.name != "unknown tree without identity" {
					onEvent(agent.Event{Type: "process.started", Data: json.RawMessage(`{"pid":999999}`)})
				}
				if test.change != "" {
					p := filepath.Join(req.WorkDir, test.change)
					if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(p, []byte("private unauthorized input"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if test.cancel {
					cancel()
				}
				if test.expire {
					f.s.Now = func() time.Time { return f.record.Assignment.Run.LeaseUntil.Add(time.Second) }
				}
				if test.stale {
					if err := f.s.DB.Update(context.Background(), func(tx *store.Tx) error {
						var task domain.Task
						if err := tx.Get("task", f.record.Assignment.Task.ID, &task); err != nil {
							return err
						}
						task.Generation++
						return tx.Put("task", task.ID, task)
					}); err != nil {
						t.Fatal(err)
					}
				}
				return agent.Result{ExitCode: test.exit, TreeStopped: test.quiet, OutputText: test.output}, nil
			}
			f.perform(ctx)
			snap := f.snapshot(t)
			if len(snap.ScopeRequests) != 0 || f.artifactCalls != 0 || len(snap.Candidates) != 0 || !reflect.DeepEqual(snap.Tasks[0].AllowedPaths, []string{"test/**"}) {
				t.Fatal("unsafe result requested/granted scope or material", snap)
			}
			if !test.expire && !test.stale && f.scopeCalls != 0 {
				t.Fatal("unsafe executor intent reached scope endpoint")
			}
			if !test.quiet && snap.Runs[0].Quiescent {
				t.Fatal("unknown tree reported stopped")
			}
		})
	}
}

func TestNativeBlockedIntentUsesExistingBlockAndNeverSnapshots(t *testing.T) {
	f := newIntentFixture(t)
	f.r.execute = func(context.Context, agent.Request, func(agent.Event)) (agent.Result, error) {
		return agent.Result{TreeStopped: true, OutputText: `{"version":1,"status":"blocked","requested_paths":[],"reason":"Major architecture change requires owner decision","summary":"Stopped before edits"}`}, nil
	}
	f.perform(context.Background())
	snap := f.snapshot(t)
	if f.blockCalls != 1 || f.scopeCalls != 0 || f.artifactCalls != 0 || f.completeCalls != 1 || snap.Runs[0].State != "stopped" || !snap.Runs[0].Quiescent || snap.Tasks[0].HoldReason != "human_decision" || snap.Tasks[0].Repairs != 0 || snap.Tasks[0].Retries != 0 {
		t.Fatal("blocked intent bypassed existing owner gate", snap)
	}
}

func TestNativeCompletedIntentStillRequiresActualAuthorizedChange(t *testing.T) {
	for _, path := range []string{"", "src/greeting.mjs", "test/greeting.test.mjs"} {
		t.Run("path="+path, func(t *testing.T) {
			f := newIntentFixture(t)
			f.r.execute = func(_ context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
				if path != "" {
					if err := os.WriteFile(filepath.Join(req.WorkDir, path), []byte("// actual private change\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return agent.Result{TreeStopped: true, OutputText: `{"version":1,"status":"completed","requested_paths":[],"reason":"","summary":"Implementation finished"}`}, nil
			}
			f.perform(context.Background())
			snap := f.snapshot(t)
			if f.scopeCalls != 0 {
				t.Fatal("completed intent discovered scope")
			}
			head, err := f.r.git.Head(context.Background(), f.record.WorkDir)
			if err != nil {
				t.Fatal(err)
			}
			if path == "test/greeting.test.mjs" {
				if head == f.base || f.artifactCalls != 1 || len(snap.Candidates) != 1 || snap.Runs[0].State != "succeeded" {
					t.Fatal("authorized actual diff/material was not verified", snap)
				}
			} else if head != f.base || f.artifactCalls != 0 || len(snap.Candidates) != 0 {
				t.Fatal("completed prose authorized missing/outside changes", snap)
			}
		})
	}
}

func TestNativeIntentDeliveryIsFiniteAndNeverGenericFailure(t *testing.T) {
	f := newIntentFixture(t)
	f.lostScopeACK = true
	f.r.execute = func(context.Context, agent.Request, func(agent.Event)) (agent.Result, error) {
		return agent.Result{TreeStopped: true, OutputText: scopeIntentText()}, nil
	}
	f.perform(context.Background())
	f.r.flush(context.Background())
	f.r.flush(context.Background())
	if f.scopeCalls != maxIntentAttempts || f.completeCalls != 1 {
		t.Fatal("unbounded receipt attempts", f.scopeCalls, f.completeCalls)
	}
	snap := f.snapshot(t)
	if snap.Runs[0].State != "stopped" || !snap.Runs[0].Quiescent || snap.Tasks[0].Repairs != 0 || snap.Tasks[0].Retries != 0 || f.artifactCalls != 0 {
		t.Fatal("scope uncertainty became generic retry/material", snap)
	}
	if _, err := os.Stat(f.r.spoolPath(f.record.Assignment.Run.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("completed handoff not acknowledged", err)
	}
}

func TestNativeJSONLExecutorCarriesSchemaAndScopeIntentThroughRealStoppedProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix native-protocol CLI fixture")
	}
	f := newIntentFixture(t)
	f.record.WorkDir = filepath.Join(f.r.config.DataDir, "Coordica (pilot)", "workspace")
	cli := filepath.Join(t.TempDir(), "fixture-codex")
	event, err := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": scopeIntentText()}})
	if err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
schema=''
previous=''
model=0
isolated=0
for arg in "$@"; do
  if [ "$previous" = '--output-schema' ]; then schema="$arg"; fi
  if [ "$previous" = '--model' ] && [ "$arg" = 'gpt-6.1-sol' ]; then model=1; fi
  if [ "$arg" = '--ignore-user-config' ]; then isolated=1; fi
  previous="$arg"
done
if [ "$schema" != '../execution.schema.json' ] || [ ! -r "$schema" ] || [ "$model$isolated" != '11' ]; then exit 42; fi
cat >/dev/null
printf '%s\n' '{"type":"thread.started","thread_id":"native-jsonl-fixture"}'
printf '%s\n' '` + string(event) + `'
printf '%s\n' '{"type":"turn.completed"}'
`
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	f.r.config.Executables["codex"] = cli
	f.r.execute = f.r.registry.Execute
	f.perform(context.Background())
	snap := f.snapshot(t)
	if f.scopeCalls != 1 || f.completeCalls != 1 || f.artifactCalls != 0 || snap.Runs[0].SessionID != "native-jsonl-fixture" || !snap.Runs[0].Quiescent || snap.Runs[0].State != "stopped" || len(snap.ScopeRequests) != 1 || snap.Tasks[0].Repairs != 0 || snap.Tasks[0].Retries != 0 {
		t.Fatal("native process/schema/protocol bridge failed", snap)
	}
}

func TestNativeIntentWithoutReceiptStopsWithoutOfflineRetry(t *testing.T) {
	f := newIntentFixture(t)
	f.rejectScope = true
	f.r.execute = func(context.Context, agent.Request, func(agent.Event)) (agent.Result, error) {
		return agent.Result{TreeStopped: true, OutputText: scopeIntentText()}, nil
	}
	f.perform(context.Background())
	snap := f.snapshot(t)
	if f.scopeCalls != 1 || f.completeCalls != 1 || f.artifactCalls != 0 || len(snap.ScopeRequests) != 0 || snap.Tasks[0].HoldReason != "human_decision" || snap.Tasks[0].Repairs != 0 || snap.Tasks[0].Retries != 0 || !snap.Runs[0].Quiescent || snap.Runs[0].State != "stopped" {
		t.Fatal("missing scope receipt was mapped to generic retry or grant", snap)
	}
}

func TestPendingNativeIntentCannotSubmitUnknownTreeAfterRestart(t *testing.T) {
	f := newIntentFixture(t)
	intent, err := domain.ParseExecutionIntent(scopeIntentText())
	if err != nil {
		t.Fatal(err)
	}
	f.record.Intent = &intentHandoff{Intent: intent, Key: intentKey(f.record.Assignment.Run), Completion: domain.CompleteRequest{Generation: f.record.Assignment.Run.Generation, Status: "stopped", IntentStatus: "scope_requested", Quiescent: false}}
	if err := writePrivateJSON(f.r.spoolPath(f.record.Assignment.Run.ID), f.record); err != nil {
		t.Fatal(err)
	}
	if err := f.r.recoverRecords(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.scopeCalls != 0 || f.completeCalls != 0 {
		t.Fatal("restart fabricated stop evidence for a scope request")
	}
	slots, err := f.r.occupiedSlots()
	if err != nil || slots != 1 {
		t.Fatal("unknown pending intent released local execution slot", slots, err)
	}
}

func TestLegacyPhaseAToolsKeepTheirExistingCompletionProtocol(t *testing.T) {
	for _, custom := range []bool{false, true} {
		t.Run(map[bool]string{false: "Phase A builtin", true: "Phase A custom tool"}[custom], func(t *testing.T) {
			f := newIntentFixture(t)
			f.record.Assignment.GoalContext = nil
			if custom {
				def := agent.Definition{ID: "legacy-fixture", Executables: []string{"unused-fixture"}, Protocol: agent.ProtocolACP, CommitMode: "runner", Cancel: true, Review: true}
				if err := f.r.registry.Register(def); err != nil {
					t.Fatal(err)
				}
				f.record.Assignment.Run.Tool = def.ID
			}
			f.r.execute = func(_ context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
				if req.OutputSchemaPath != "" || strings.Contains(req.Prompt, nativeIntentPrompt) {
					t.Fatal("native schema leaked into legacy/custom protocol")
				}
				if err := os.WriteFile(filepath.Join(req.WorkDir, "test/greeting.test.mjs"), []byte("// actual legacy change\n"), 0600); err != nil {
					t.Fatal(err)
				}
				return agent.Result{TreeStopped: true, OutputText: "Need more scope; this prose must remain legacy and never request it"}, nil
			}
			f.perform(context.Background())
			snap := f.snapshot(t)
			if f.scopeCalls != 0 || f.artifactCalls != 1 || snap.Runs[0].State != "succeeded" || len(snap.Candidates) != 1 {
				t.Fatal("legacy/custom completion changed", snap)
			}
		})
	}
}

func TestPendingScopeReplayRechecksUnchangedPhysicalWorkspace(t *testing.T) {
	f := newIntentFixture(t)
	f.lostScopeACK = true
	f.r.execute = func(_ context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
		if err := os.WriteFile(filepath.Join(req.WorkDir, "test/greeting.test.mjs"), []byte("original authorized work"), 0600); err != nil {
			t.Fatal(err)
		}
		return agent.Result{TreeStopped: true, OutputText: scopeIntentText()}, nil
	}
	f.perform(context.Background())
	if f.scopeCalls != 2 || f.completeCalls != 0 {
		t.Fatal("missing pending receipt")
	}
	if err := os.WriteFile(filepath.Join(f.record.WorkDir, "src/greeting.mjs"), []byte("unexpected private edit after stopping"), 0600); err != nil {
		t.Fatal(err)
	}
	f.lostScopeACK = false
	if err := f.r.recoverRecords(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.scopeCalls != 2 || f.completeCalls != 1 || f.artifactCalls != 0 {
		t.Fatal("restart submitted scope or snapshotted unauthorized changed workspace")
	}
	if f.snapshot(t).Runs[0].ScopePreservation != nil {
		t.Fatal("completion attested stale evidence after a lost request response")
	}
	dir := scopePreservationDir(f.r.config.DataDir, f.record.Assignment.Run.ID)
	local, err := loadScopeRecord(dir)
	if err != nil || len(local.Entries) != 1 || local.Entries[0].SHA256 != scopeDigest([]byte("original authorized work")) {
		t.Fatal("original journal lost or replaced", err)
	}
	head, err := f.r.git.Head(context.Background(), f.record.WorkDir)
	if err != nil || head != f.base {
		t.Fatal("restart changed fixed base", err)
	}
}

func TestNativeScopePreservesAuthorizedPartialEdits(t *testing.T) {
	f := newIntentFixture(t)
	f.r.execute = func(_ context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
		if err := os.WriteFile(filepath.Join(req.WorkDir, "test/greeting.test.mjs"), []byte("// retained authorized work\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return agent.Result{TreeStopped: true, OutputText: scopeIntentText()}, nil
	}
	f.perform(context.Background())
	if f.scopeCalls != 1 || f.artifactCalls != 0 || f.completeCalls != 1 {
		t.Fatal("preserved scope request did not stop without candidate")
	}
	var in domain.RunScopeRequest
	if err := json.Unmarshal([]byte(f.scopeBodies[0]), &in); err != nil {
		t.Fatal(err)
	}
	if in.Preservation == nil || in.Preservation.State != "preserved" || len(in.Preservation.Changes) != 1 || in.Preservation.Changes[0].Path != "test/greeting.test.mjs" {
		t.Fatal("missing exact preservation metadata", in.Preservation)
	}
	saved, err := loadScopeRecord(scopePreservationDir(f.r.config.DataDir, f.record.Assignment.Run.ID))
	if err != nil || saved.Receipt.ManifestSHA256 != in.Preservation.ManifestSHA256 {
		t.Fatal("original private receipt unavailable", err)
	}
	if got, err := os.ReadFile(filepath.Join(f.record.WorkDir, "test/greeting.test.mjs")); err != nil || string(got) != "// retained authorized work\n" {
		t.Fatal("original authorized work was lost")
	}
}

func TestFixedHandoffDigestMismatchNeverStartsAgent(t *testing.T) {
	f := newIntentFixture(t)
	f.record.Assignment.Run.FixedHandoffDigest = strings.Repeat("0", 64)
	called := false
	f.r.execute = func(context.Context, agent.Request, func(agent.Event)) (agent.Result, error) {
		called = true
		return agent.Result{}, errors.New("never execute")
	}
	f.perform(context.Background())
	if called || f.artifactCalls != 0 || f.completeCalls != 1 {
		t.Fatal("corrupt material reached Agent", called, f.artifactCalls, f.completeCalls)
	}
	snap := f.snapshot(t)
	if len(snap.Runs) != 1 || !snap.Runs[0].Quiescent || snap.Tasks[0].HoldReason == "" {
		t.Fatal("mismatch did not persist stopped failure", snap)
	}
}

func TestFixedHandoffDigestUnknownTreeRetainsExecutionFence(t *testing.T) {
	f := newIntentFixture(t)
	f.record.Assignment.Run.FixedHandoffDigest = strings.Repeat("0", 64)
	called := false
	f.r.execute = func(context.Context, agent.Request, func(agent.Event)) (agent.Result, error) {
		called = true
		return agent.Result{}, errors.New("never execute")
	}
	f.r.fixedMaterialDigest = func(context.Context, string, gitops.OID) (string, error) {
		return "", errors.Join(process.ErrTreeNotStopped, gitops.ErrGit, errors.New("fixture-private-git-output"))
	}
	f.perform(context.Background())
	snap := f.snapshot(t)
	if called || f.artifactCalls != 0 || f.completeCalls != 1 || len(snap.Runs) != 1 || snap.Runs[0].Quiescent {
		t.Fatal("uncertain Git tree incorrectly released execution fence", called, f.completeCalls, snap.Runs)
	}
	if strings.Contains(snap.Runs[0].Detail, "fixture-private-git-output") {
		t.Fatal("raw verification diagnostic leaked")
	}
}
