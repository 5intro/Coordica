package runtime

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"coordica/internal/store"
)

type turnFixturePort struct {
	countedBindingPort
	turns atomic.Int32
	run   func(context.Context, Binding, string) (TerminalTurn, error)
}

func (p *turnFixturePort) RunText(ctx context.Context, binding Binding, text string) (TerminalTurn, error) {
	p.turns.Add(1)
	return p.run(ctx, binding, text)
}

func readyTurnFixture(t *testing.T, port *turnFixturePort, actions ...Action) (ledgerFixture, *BindingProducer, Binding) {
	t.Helper()
	f, p, task, run := bindingFixture(t, port, actions...)
	prepared := prepareFixture(t, f, p, task, run)
	binding, err := p.Produce(t.Context(), f.cred, prepared.ID)
	if err != nil {
		t.Fatal(err)
	}
	return f, p, binding
}

func turnFixtureRequest(binding Binding, ordinal int, text string) TurnRunRequest {
	return TurnRunRequest{BindingID: binding.ID, Generation: binding.Generation, ExpectedVersion: binding.Version, Ordinal: ordinal, Text: text}
}

func TestRunTextTurnClaimsBeforeIOAndDoesNotReplay(t *testing.T) {
	firstEntered := make(chan Binding, 1)
	completeFirst := make(chan struct{})
	port := &turnFixturePort{run: func(ctx context.Context, binding Binding, text string) (TerminalTurn, error) {
		if text == "first prompt" {
			firstEntered <- binding
			select {
			case <-completeFirst:
				return TerminalTurn{NativeTurnID: "first-native-turn", Status: "completed", Text: "first output"}, nil
			case <-ctx.Done():
				return TerminalTurn{}, ctx.Err()
			}
		}
		return TerminalTurn{NativeTurnID: "second-native-turn", Status: "completed", Text: "second output"}, nil
	}}
	f, p, binding := readyTurnFixture(t, port, StartTurn)
	first := turnFixtureRequest(binding, 1, "first prompt")
	second := turnFixtureRequest(binding, 2, "second prompt")
	if _, err := p.RunTextTurn(t.Context(), f.cred, second); !errors.Is(err, ErrConflict) || port.turns.Load() != 0 {
		t.Fatalf("second turn started before first claim: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type turnCall struct {
		result TurnResult
		err    error
	}
	call := make(chan turnCall, 1)
	go func() {
		result, err := p.RunTextTurn(ctx, f.cred, first)
		call <- turnCall{result, err}
	}()
	select {
	case got := <-firstEntered:
		if got != binding {
			t.Fatalf("port received another binding: %+v", got)
		}
	case <-ctx.Done():
		t.Fatal("first turn did not reach port")
	}
	pending, err := f.ledger.ReadTurnResults(ctx, f.cred, binding.ID)
	if err != nil || len(pending) != 1 || pending[0].Status != "pending" || pending[0].Text != "" || pending[0].NativeTurnID != "" {
		t.Fatalf("native call began without a private, exact pending claim: %+v %v", pending, err)
	}
	for _, request := range []TurnRunRequest{first, second} {
		if _, err := p.RunTextTurn(ctx, f.cred, request); !errors.Is(err, ErrConflict) || port.turns.Load() != 1 {
			t.Fatalf("started an additional turn during pending ordinal 1: %v", err)
		}
	}
	close(completeFirst)
	firstCall := <-call
	if firstCall.err != nil || firstCall.result.NativeTurnID != "first-native-turn" || firstCall.result.Text != "first output" {
		t.Fatalf("first terminal result = %+v", firstCall)
	}
	secondResult, err := p.RunTextTurn(ctx, f.cred, second)
	if err != nil || secondResult.NativeTurnID != "second-native-turn" || secondResult.Text != "second output" {
		t.Fatalf("second terminal result = %+v, %v", secondResult, err)
	}
	for _, request := range []TurnRunRequest{first, second} {
		if _, err := p.RunTextTurn(ctx, f.cred, request); !errors.Is(err, ErrConflict) || port.turns.Load() != 2 {
			t.Fatalf("terminal ordinal replay called native port again: %v", err)
		}
	}
	release, err := p.Release(ctx, f.cred, BindingRequest{Key: "release", BindingID: binding.ID,
		Generation: binding.Generation, ExpectedVersion: binding.Version})
	if err != nil || !release.CleanupStopped || port.stops.Load() != 1 {
		t.Fatalf("release lost separate process-stop evidence: %+v %v", release, err)
	}
	reopenFixture(t, &f)
	results, err := f.ledger.ReadTurnResults(t.Context(), f.cred, binding.ID)
	if err != nil || len(results) != 2 || results[0] != firstCall.result || results[1] != secondResult {
		t.Fatalf("reopened ledger lost exact ordered results: %+v %v", results, err)
	}
}

func TestRunTextTurnRequiresSeparateGrant(t *testing.T) {
	port := &turnFixturePort{}
	f, p, binding := readyTurnFixture(t, port)
	if _, err := p.RunTextTurn(t.Context(), f.cred, turnFixtureRequest(binding, 1, "prompt")); !errors.Is(err, ErrForbidden) || port.turns.Load() != 0 {
		t.Fatalf("session.control/Continue granted native turn execution: %v", err)
	}
}

func TestRunTextTurnRejectsWrongFenceAndCredentialBeforeIO(t *testing.T) {
	port := &turnFixturePort{run: func(context.Context, Binding, string) (TerminalTurn, error) {
		return TerminalTurn{NativeTurnID: "owned-turn", Status: "completed", Text: "owned answer"}, nil
	}}
	f, p, binding := readyTurnFixture(t, port, StartTurn)
	request := turnFixtureRequest(binding, 1, "prompt")
	wrongGeneration, wrongVersion := request, request
	wrongGeneration.Generation++
	wrongVersion.ExpectedVersion++
	for _, wrong := range []TurnRunRequest{wrongGeneration, wrongVersion} {
		if _, err := p.RunTextTurn(t.Context(), f.cred, wrong); !errors.Is(err, ErrConflict) {
			t.Fatalf("wrong turn fence did not conflict: %v", err)
		}
	}
	wrongCredential := Credential{PrincipalID: f.cred.PrincipalID, Token: strings.Repeat("fixture-wrong-", 4)}
	if _, err := p.RunTextTurn(t.Context(), wrongCredential, request); !errors.Is(err, ErrForbidden) || port.turns.Load() != 0 {
		t.Fatalf("unauthorized or wrong-fenced turn reached the port: %v", err)
	}
	if _, err := p.RunTextTurn(t.Context(), f.cred, request); err != nil {
		t.Fatal(err)
	}
	if results, err := f.ledger.ReadTurnResults(t.Context(), wrongCredential, binding.ID); !errors.Is(err, ErrForbidden) || results != nil {
		t.Fatalf("unauthorized read disclosed turns: %+v %v", results, err)
	}
}

func TestRunTextTurnRejectsFailureTextAndDoesNotStartAgain(t *testing.T) {
	for _, scenario := range []struct {
		name     string
		terminal TerminalTurn
		portErr  error
		status   string
		wantErr  error
	}{
		{"failed", TerminalTurn{NativeTurnID: "fixture-failed", Status: "failed", Text: "private-partial"}, nil, "failed", ErrTurnFailed},
		{"interrupted", TerminalTurn{NativeTurnID: "fixture-interrupted", Status: "interrupted", Text: "private-partial"}, nil,
			"interrupted", ErrTurnInterrupted},
		{"rejected", TerminalTurn{Status: "rejected"}, nil, "rejected", ErrTurnRejected},
		{"unknown", TerminalTurn{NativeTurnID: "fixture-unconfirmed", Status: "completed", Text: "private-partial"},
			errors.New("private-port-error"), "unknown", ErrOutcomeUnknown},
		{"empty completion", TerminalTurn{NativeTurnID: "fixture-unconfirmed", Status: "completed", Text: " \t"},
			nil, "unknown", ErrOutcomeUnknown},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			port := &turnFixturePort{run: func(context.Context, Binding, string) (TerminalTurn, error) {
				return scenario.terminal, scenario.portErr
			}}
			f, p, binding := readyTurnFixture(t, port, StartTurn)
			result, err := p.RunTextTurn(t.Context(), f.cred, turnFixtureRequest(binding, 1, "prompt"))
			if !errors.Is(err, scenario.wantErr) || strings.Contains(err.Error(), "private-") ||
				result.Status != scenario.status || result.NativeTurnID != scenario.terminal.NativeTurnID || result.Text != "" {
				t.Fatalf("wrong terminal classification or private output leaked: %+v %v", result, err)
			}
			if _, err := p.RunTextTurn(t.Context(), f.cred, turnFixtureRequest(binding, 2, "follow-up")); !errors.Is(err, ErrConflict) || port.turns.Load() != 1 {
				t.Fatalf("second turn started without successful first result: %v", err)
			}
			results, err := f.ledger.ReadTurnResults(t.Context(), f.cred, binding.ID)
			if err != nil || len(results) != 1 || results[0] != result {
				t.Fatalf("failure fact was not durable: %+v %v", results, err)
			}
		})
	}
}

func TestRunTextTurnFencesReusedIDAndRevokedCompletion(t *testing.T) {
	t.Run("reused native ID", func(t *testing.T) {
		port := &turnFixturePort{run: func(context.Context, Binding, string) (TerminalTurn, error) {
			return TerminalTurn{NativeTurnID: "same-native-turn", Status: "completed", Text: "fixture-output"}, nil
		}}
		f, p, binding := readyTurnFixture(t, port, StartTurn)
		if _, err := p.RunTextTurn(t.Context(), f.cred, turnFixtureRequest(binding, 1, "first")); err != nil {
			t.Fatal(err)
		}
		result, err := p.RunTextTurn(t.Context(), f.cred, turnFixtureRequest(binding, 2, "second"))
		if !errors.Is(err, ErrOutcomeUnknown) || !errors.Is(err, ErrConflict) || result != (TurnResult{}) {
			t.Fatalf("same native ID produced a second result: %+v %v", result, err)
		}
		results, err := f.ledger.ReadTurnResults(t.Context(), f.cred, binding.ID)
		if err != nil || len(results) != 2 || results[0].Status != "completed" || results[1].Status != "unknown" ||
			results[1].NativeTurnID != "" || results[1].Text != "" {
			t.Fatalf("reused ID corrupted original result or leaked output: %+v %v", results, err)
		}
	})
	t.Run("revoked turn authority", func(t *testing.T) {
		port := &turnFixturePort{}
		f, p, binding := readyTurnFixture(t, port, StartTurn)
		port.run = func(ctx context.Context, _ Binding, _ string) (TerminalTurn, error) {
			f.config.Actions = []Action{Read, SessionControl}
			if _, err := f.manager.ConfigureGrant(ctx, f.config, 2); err != nil {
				t.Fatal(err)
			}
			return TerminalTurn{NativeTurnID: "revoked-turn", Status: "completed", Text: "private-revoked-output"}, nil
		}
		result, err := p.RunTextTurn(t.Context(), f.cred, turnFixtureRequest(binding, 1, "prompt"))
		if !errors.Is(err, ErrOutcomeUnknown) || !errors.Is(err, ErrForbidden) || result != (TurnResult{}) {
			t.Fatalf("revoked call exposed a native result: %+v %v", result, err)
		}
		results, err := f.ledger.ReadTurnResults(t.Context(), f.cred, binding.ID)
		if err != nil || len(results) != 1 || results[0].Status != "unknown" || results[0].NativeTurnID != "" || results[0].Text != "" {
			t.Fatalf("revoked completion persisted private output: %+v %v", results, err)
		}
	})
}

func TestReleaseWaitsForDurableTurnSettlement(t *testing.T) {
	port := &turnFixturePort{}
	f, p, binding := readyTurnFixture(t, port, StartTurn)
	request := BindingRequest{Key: "release", BindingID: binding.ID, Generation: binding.Generation, ExpectedVersion: binding.Version}
	port.run = func(ctx context.Context, _ Binding, text string) (TerminalTurn, error) {
		if _, err := p.Release(ctx, f.cred, request); !errors.Is(err, ErrConflict) || port.stops.Load() != 0 {
			t.Fatalf("release claimed a pending turn: %v", err)
		}
		if text == "first" {
			return TerminalTurn{NativeTurnID: "first-native-turn", Status: "completed", Text: "first answer"}, nil
		}
		return TerminalTurn{NativeTurnID: "second-native-turn"}, ErrOutcomeUnknown
	}
	if _, err := p.RunTextTurn(t.Context(), f.cred, turnFixtureRequest(binding, 1, "first")); err != nil {
		t.Fatal(err)
	}
	result, err := p.RunTextTurn(t.Context(), f.cred, turnFixtureRequest(binding, 2, "second"))
	if !errors.Is(err, ErrOutcomeUnknown) || result.Status != "unknown" || result.Text != "" {
		t.Fatalf("unsettled native outcome became a completed turn: %+v %v", result, err)
	}
	released, err := p.Release(t.Context(), f.cred, request)
	if err != nil || released.State != "released" || !released.CleanupStopped || port.stops.Load() != 1 {
		t.Fatalf("resolved claim prevented bounded process cleanup: %+v %v", released, err)
	}
}

func TestRunTextTurnLateFinishCannotCrossRecoveryGeneration(t *testing.T) {
	port := &turnFixturePort{}
	f, p, binding := readyTurnFixture(t, port, StartTurn)
	port.run = func(ctx context.Context, _ Binding, _ string) (TerminalTurn, error) {
		recovered, err := p.RecoverUnknown(ctx, f.cred, BindingRequest{Key: "fence", BindingID: binding.ID,
			Generation: binding.Generation, ExpectedVersion: binding.Version})
		if err != nil || recovered.Generation != binding.Generation+1 || port.stops.Load() != 0 {
			t.Fatalf("explicit recovery did not fence the generation: %+v %v", recovered, err)
		}
		return TerminalTurn{NativeTurnID: "late-native-turn", Status: "completed", Text: "private-late-output"}, nil
	}
	result, err := p.RunTextTurn(t.Context(), f.cred, turnFixtureRequest(binding, 1, "prompt"))
	if !errors.Is(err, ErrOutcomeUnknown) || !errors.Is(err, ErrConflict) || result != (TurnResult{}) {
		t.Fatalf("recovery race accepted a stale terminal result: %+v %v", result, err)
	}
	if results, err := f.ledger.ReadTurnResults(t.Context(), f.cred, binding.ID); !errors.Is(err, ErrConflict) || results != nil {
		t.Fatalf("current generation read a stale result: %+v %v", results, err)
	}
	var stored TurnResult
	err = f.db.View(t.Context(), func(tx *store.Tx) error {
		return tx.Get(kindTurnResult, turnResultKey(binding.ID, 1), &stored)
	})
	if err != nil || !sameTurnScope(stored, binding, 1) || stored.Status != "unknown" || stored.NativeTurnID != "" || stored.Text != "" {
		t.Fatalf("recovery race lost the original claim or retained stale output: %+v %v", stored, err)
	}
}
