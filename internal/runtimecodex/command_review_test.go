package runtimecodex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"coordica/internal/agent/appserver"
	"coordica/internal/domain"
	"coordica/internal/runtime"
	"coordica/internal/store"
)

type reviewSession struct {
	db         *store.Store
	path, work string
	cred       runtime.Credential
	port       *Port
	producer   *runtime.BindingProducer
	reviews    *runtime.CommandReviews
	binding    runtime.Binding
}

func checkReviewError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (s *reviewSession) open(t *testing.T, ctx context.Context, config runtime.BindingConfig, reviewer string, options ...string) {
	t.Helper()
	db, err := store.Open(s.path)
	checkReviewError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	exe, err := os.Executable()
	checkReviewError(t, err)
	env := []string{reviewFixtureEnv + "=" + reviewer, "HOME=" + s.work, "CODEX_HOME=" + s.work, "GORACE=atexit_sleep_ms=0"}
	for _, key := range []string{"SystemRoot", "WINDIR"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	port, err := New(ctx, config, appserver.Config{Executable: exe, Directory: s.work, Env: append(env, options...), Experimental: true})
	checkReviewError(t, err)
	t.Cleanup(func() {
		if err := port.Close(); err != nil {
			t.Errorf("fixture process stop unconfirmed: %v", err)
		}
	})
	s.db, s.port = db, port
	s.producer, err = runtime.NewBindingProducer(db, config, port)
	checkReviewError(t, err)
	s.reviews, err = runtime.NewCommandReviews(s.producer)
	checkReviewError(t, err)
}

func prepareReviewSession(t *testing.T, ctx context.Context, reviewer string, options ...string) reviewSession {
	t.Helper()
	work, err := filepath.EvalSymlinks(t.TempDir())
	checkReviewError(t, err)
	s := reviewSession{path: filepath.Join(t.TempDir(), "review.db"), work: work,
		cred: runtime.Credential{PrincipalID: "fixture-owner", Token: strings.Repeat("test-only", 5)}}
	target := runtime.Target{InstanceID: "instance", InstanceVersion: 1, NodeID: "node", Harness: "codex",
		Model: "fixture-model", Effort: "medium", WorkspaceRef: "fixture-workspace"}
	config := runtime.BindingConfig{Target: target, InstanceConfigRef: "fixture-config", ProfileRef: "fixture-profile",
		WorkspaceFingerprint: "fixture-workspace", ProtocolVersion: "codex-app-server-jsonrpc",
		ApprovalPolicy: "untrusted", ApprovalsReviewer: "user", Sandbox: "read-only"}
	s.open(t, ctx, config, reviewer, options...)
	manager := runtime.NewManager(s.db)
	_, err = manager.ConfigureInstance(ctx, runtime.Instance{ID: target.InstanceID, ApplicationID: "fixture", NodeID: target.NodeID,
		Harness: target.Harness, ConfigRef: config.InstanceConfigRef, Enabled: true, Support: "unknown"}, 0)
	checkReviewError(t, err)
	_, err = manager.ConfigureGrant(ctx, runtime.GrantConfig{Token: s.cred.Token, Grant: runtime.Grant{
		ID: s.cred.PrincipalID, ApplicationID: "fixture", Enabled: true,
		Actions: []runtime.Action{runtime.Submit, runtime.Register, runtime.Read, runtime.SessionControl, runtime.StartTurn, runtime.ReviewCommand},
		Targets: []runtime.TargetScope{{InstanceID: target.InstanceID, NodeID: target.NodeID}}}}, 0)
	checkReviewError(t, err)
	ledger := runtime.New(s.db)
	task, err := ledger.SubmitTask(ctx, s.cred, runtime.SubmitTaskRequest{Key: "submit", Title: "Review a synthetic command"})
	checkReviewError(t, err)
	run, err := ledger.RegisterRun(ctx, s.cred, runtime.RegisterRunRequest{Key: "register", TaskID: task.Task.ID,
		ExpectedVersion: task.Task.Version, ExpectedContextVersion: task.Context.Version, Target: target})
	checkReviewError(t, err)
	task, err = ledger.ReadTask(ctx, s.cred, task.Task.ID)
	checkReviewError(t, err)
	s.binding, err = s.producer.PrepareBinding(ctx, s.cred, runtime.PrepareBindingRequest{Key: "prepare", TaskID: task.Task.ID,
		RunID: run.Run.ID, RunGeneration: run.Run.Generation, ExpectedVersion: task.Task.Version})
	checkReviewError(t, err)
	return s
}

func (s reviewSession) assertWire(t *testing.T, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.work, reviewTrace))
	if err != nil || string(data) != want {
		t.Fatalf("app-server received %q, want %q: %v", data, want, err)
	}
}

func TestCommandReviewRequiresReportedHumanReviewer(t *testing.T) {
	for _, reviewer := range []string{"missing", "auto_review"} {
		t.Run(reviewer, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			s := prepareReviewSession(t, ctx, reviewer)
			b, err := s.producer.Produce(ctx, s.cred, s.binding.ID)
			if !errors.Is(err, runtime.ErrOutcomeUnknown) || b.State == "ready" {
				t.Fatalf("unconfirmed reviewer reached ready: %+v %v", b, err)
			}
			s.assertWire(t, reviewStart)
		})
	}
}

type reviewOutcome struct {
	result runtime.TurnResult
	err    error
}

func (s reviewSession) startTurn(ctx context.Context) <-chan reviewOutcome {
	b := s.binding
	done := make(chan reviewOutcome, 1)
	go func() {
		res, err := s.reviews.RunTextTurn(ctx, s.cred, runtime.TurnRunRequest{BindingID: b.ID, Generation: b.Generation,
			ExpectedVersion: b.Version, Ordinal: 1, Text: "fixture prompt"})
		done <- reviewOutcome{res, err}
	}()
	return done
}

func (s reviewSession) begin(t *testing.T, ctx context.Context) (runtime.CommandReview, <-chan reviewOutcome) {
	t.Helper()
	b := s.binding
	done := s.startTurn(ctx)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		r, err := s.reviews.Read(ctx, s.cred, b.ID)
		if err == nil {
			if r.State != "pending" || r.ID == "" || r.Version < 1 || r.Digest == "" || r.Decision != "" || r.ProcessID <= 0 ||
				r.Command != reviewCommand || r.Directory != s.work || r.BindingID != b.ID || r.BindingGeneration != b.Generation ||
				r.RunID != b.RunID || r.RunGeneration != b.RunGeneration || r.TaskID != b.TaskID || r.OwnerID != b.OwnerID ||
				r.OpenCommandID != b.CommandID || r.NativeID != b.NativeID || r.NativeTurnID != reviewTurn || r.ItemID != "fixture-item" {
				t.Fatalf("unexpected pending review: %+v", r)
			}
			return r, done
		}
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatal(err)
		}
		select {
		case ended := <-done:
			t.Fatalf("turn ended before review: %+v", ended)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-tick.C:
		}
	}
}

func TestCommandReviewOneExplicitReply(t *testing.T) {
	for _, tc := range []struct {
		name, decision, nativeID string
		options                  []string
	}{
		{"accept", "accept", `7`, nil},
		{"decline", "decline", `"7"`, []string{"REVIEW_STRING_ID=1"}},
		{"resolved-without-terminal", "accept", `7`, []string{"REVIEW_LOSE_TERMINAL=1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			s := prepareReviewSession(t, ctx, "user", tc.options...)
			b, err := s.producer.Produce(ctx, s.cred, s.binding.ID)
			if err != nil || b.State != "ready" || b.NativeID.Value != reviewThread {
				t.Fatalf("opening fixture: %+v %v", b, err)
			}
			s.binding = b
			r, done := s.begin(t, ctx)
			if string(r.NativeRequestID) != tc.nativeID {
				t.Fatalf("typed request ID changed: %s", r.NativeRequestID)
			}
			decision := runtime.CommandDecision{Key: "answer", ID: r.ID, BindingID: b.ID, ExpectedVersion: r.Version,
				Generation: b.Generation, Digest: r.Digest, Decision: tc.decision}
			stale := decision
			stale.Digest = strings.Repeat("a", 64)
			if _, err = s.reviews.Decide(ctx, s.cred, stale); !errors.Is(err, runtime.ErrConflict) {
				t.Fatal("accepted a different review digest")
			}
			start := reviewStart + fmt.Sprintf("turn/start %d\n", r.ProcessID)
			s.assertWire(t, start)
			answer, err := s.reviews.Decide(ctx, s.cred, decision)
			if err != nil || answer.State != "delivery_unknown" || answer.ID != r.ID || answer.Decision != tc.decision {
				t.Fatalf("missing decision receipt: %+v %v", answer, err)
			}
			replay, err := s.reviews.Decide(ctx, s.cred, decision)
			if err != nil || replay.ID != r.ID || replay.Decision != tc.decision || replay.State != "delivery_unknown" {
				t.Fatalf("lost idempotent receipt: %+v %v", replay, err)
			}
			decision.Key = "second"
			if _, err = s.reviews.Decide(ctx, s.cred, decision); !errors.Is(err, runtime.ErrConflict) {
				t.Fatal("review was answerable twice")
			}
			var outcome reviewOutcome
			select {
			case outcome = <-done:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if outcome.result.NativeTurnID != reviewTurn || outcome.result.RunID != b.RunID || outcome.result.BindingID != b.ID {
				t.Fatalf("turn identity changed: %+v", outcome)
			}
			if tc.name == "resolved-without-terminal" {
				if !errors.Is(outcome.err, runtime.ErrOutcomeUnknown) || outcome.result.Status != "unknown" || outcome.result.Text != "" {
					t.Fatalf("resolved without turn evidence: %+v", outcome)
				}
			} else if outcome.err != nil || outcome.result.Status != "completed" || outcome.result.Text != "fixture reply" {
				t.Fatalf("missing terminal turn: %+v", outcome)
			}
			s.checkReopened(t, ctx, r, decision, outcome.result)
			s.assertWire(t, start+fmt.Sprintf("reply %s {\"decision\":%q}\n", tc.nativeID, tc.decision))
		})
	}
}

func (s reviewSession) checkReopened(t *testing.T, ctx context.Context, r runtime.CommandReview,
	decision runtime.CommandDecision, original runtime.TurnResult,
) {
	t.Helper()
	b := s.binding
	released, err := s.producer.Release(ctx, s.cred, runtime.BindingRequest{Key: "release", BindingID: b.ID,
		Generation: b.Generation, ExpectedVersion: b.Version})
	if err != nil || !released.CleanupStopped {
		t.Fatalf("fixture stop not confirmed: %+v %v", released, err)
	}
	checkReviewError(t, s.db.Close())
	s.open(t, ctx, b.Config, "user")
	stored, err := s.reviews.Read(ctx, s.cred, b.ID)
	if err != nil || stored.ID != r.ID || stored.Digest != r.Digest || stored.State != "delivery_unknown" || stored.Decision != decision.Decision ||
		stored.Command != "" || stored.Directory != "" || string(stored.NativeRequestID) != string(r.NativeRequestID) {
		t.Fatalf("reopened review lost its receipt or exposed command details: %+v %v", stored, err)
	}
	turns, err := runtime.New(s.db).ReadTurnResults(ctx, s.cred, b.ID)
	if err != nil || len(turns) != 1 || turns[0] != original {
		t.Fatalf("reopened turns: %+v %v", turns, err)
	}
	decision.Key, decision.ExpectedVersion = "after-reopen", stored.Version
	if _, err = s.reviews.Decide(ctx, s.cred, decision); !errors.Is(err, runtime.ErrConflict) {
		t.Fatal("reopened controller reused the answer channel")
	}
}

func TestCommandReviewResolvedBeforeDecision(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	s := prepareReviewSession(t, ctx, "user", "REVIEW_RESOLVE_FIRST=1")
	b, err := s.producer.Produce(ctx, s.cred, s.binding.ID)
	checkReviewError(t, err)
	s.binding = b
	turnCtx, stopTurn := context.WithCancel(ctx)
	defer stopTurn()
	r, done := s.begin(t, turnCtx)
	checkReviewError(t, os.WriteFile(filepath.Join(s.work, resolveGate), nil, 0600))
	for {
		current, err := s.reviews.Read(ctx, s.cred, b.ID)
		checkReviewError(t, err)
		if current.State == "expired" {
			if current.ID != r.ID || current.Decision != "" || current.Command != "" || current.Directory != "" {
				t.Fatalf("resolved request retained authority or gained an answer: %+v", current)
			}
			break
		}
		select {
		case result := <-done:
			t.Fatalf("resolution ended the turn: %+v", result)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	decision := runtime.CommandDecision{Key: "late", ID: r.ID, BindingID: b.ID, ExpectedVersion: r.Version,
		Generation: b.Generation, Digest: r.Digest, Decision: "accept"}
	if _, err := s.reviews.Decide(ctx, s.cred, decision); !errors.Is(err, runtime.ErrConflict) {
		t.Fatalf("late decision: %v", err)
	}
	stopTurn()
	select {
	case outcome := <-done:
		if outcome.result.Status != "unknown" || !errors.Is(outcome.err, runtime.ErrOutcomeUnknown) {
			t.Fatalf("resolution inferred a terminal result: %+v", outcome)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, err = s.producer.Release(ctx, s.cred, runtime.BindingRequest{Key: "release", BindingID: b.ID, Generation: b.Generation, ExpectedVersion: b.Version})
	checkReviewError(t, err)
	s.assertWire(t, reviewStart+fmt.Sprintf("turn/start %d\n", r.ProcessID))
}

// Keep turn/completed off the wire until the runtime has consumed the early
// request. Otherwise an already queued terminal can mask a premature return.
func TestCommandReviewEarlyResolutionPreservesInterruptedTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	s := prepareReviewSession(t, ctx, "user", "REVIEW_EARLY_INTERRUPTION=1")
	b, err := s.producer.Produce(ctx, s.cred, s.binding.ID)
	checkReviewError(t, err)
	s.binding = b
	capture := &s.port.slot.turns
	done := s.startTurn(ctx)
	for {
		capture.mu.Lock()
		a := capture.active
		consumed := a != nil && a.nativeID == reviewTurn && a.requested && len(a.command) == 0
		capture.mu.Unlock()
		if consumed {
			break
		}
		select {
		case outcome := <-done:
			t.Fatalf("resolved callback ended turn before native terminal: %+v", outcome)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	checkReviewError(t, os.WriteFile(filepath.Join(s.work, resolveGate), nil, 0600))
	select {
	case outcome := <-done:
		if !errors.Is(outcome.err, runtime.ErrTurnInterrupted) || outcome.result.Status != "interrupted" || outcome.result.NativeTurnID != reviewTurn ||
			outcome.result.NativeID != b.NativeID || outcome.result.BindingID != b.ID || outcome.result.RunID != b.RunID || outcome.result.Text != "" {
			t.Fatalf("lost interrupted terminal: %+v", outcome)
		}
		turns, err := runtime.New(s.db).ReadTurnResults(ctx, s.cred, b.ID)
		if err != nil || len(turns) != 1 || turns[0] != outcome.result {
			t.Fatalf("stored interruption: %+v %v", turns, err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, err = s.producer.Release(ctx, s.cred, runtime.BindingRequest{Key: "release", BindingID: b.ID, Generation: b.Generation, ExpectedVersion: b.Version})
	checkReviewError(t, err)
	wire, err := os.ReadFile(filepath.Join(s.work, reviewTrace))
	checkReviewError(t, err)
	var pid int
	if _, err := fmt.Sscanf(string(wire), reviewStart+"turn/start %d\n", &pid); err != nil || pid <= 0 {
		t.Fatalf("missing peer: %q", wire)
	}
	s.assertWire(t, reviewStart+fmt.Sprintf("turn/start %d\n", pid))
}
