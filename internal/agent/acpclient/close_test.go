package acpclient

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"coordica/internal/process"
)

const orderlyFixtureSession = "native-orderly-session"

type orderlyAttempt struct {
	status process.Result
	err    error
}

func startOrderlyAttempt(ctx context.Context, session Session) <-chan orderlyAttempt {
	done := make(chan orderlyAttempt, 1)
	go func() {
		status, err := session.CloseOrderly(ctx)
		done <- orderlyAttempt{status, err}
	}()
	return done
}

func handleOrderlyCloseFixture(scenario string, raw []byte) bool {
	var frame dshFixtureFrame
	if json.Unmarshal(raw, &frame) != nil || frame.JSONRPC != "2.0" {
		return false
	}
	switch frame.Method {
	case "initialize":
		caps := map[string]any{"close": map[string]any{}}
		if scenario == "orderly-unadvertised" {
			caps["close"] = nil
		}
		return frame.ID == 1 && frame.Params.ProtocolVersion == 1 && dshFixtureReply(frame.ID, map[string]any{
			"protocolVersion": 1, "agentCapabilities": map[string]any{"sessionCapabilities": caps},
		})
	case "session/new":
		return frame.ID == 2 && dshFixtureReply(frame.ID, map[string]string{"sessionId": orderlyFixtureSession})
	case "session/prompt":
		if frame.ID != 3 || frame.Params.SessionID != orderlyFixtureSession || scenario != "orderly-prompt-busy" {
			return false
		}
		waitFixtureContinue()
		return dshFixtureReply(frame.ID, map[string]string{"stopReason": "end_turn"})
	case "session/close":
		if frame.ID < 3 || frame.Params.SessionID != orderlyFixtureSession {
			return false
		}
		return orderlyFixtureCloseReply(scenario, frame.ID)
	default:
		return false
	}
}

func orderlyFixtureCloseReply(scenario string, id uint64) bool {
	ack := map[string]any{}
	switch scenario {
	case "orderly-close-busy", "orderly-missing-ack", "orderly-host-teardown":
		waitFixtureContinue()
	case "orderly-exit-without-ack":
		os.Exit(0)
	case "orderly-malformed-ack":
		return dshFixtureReply(id, map[string]bool{"accepted": true})
	case "orderly-ack-meta":
		ack["_meta"] = map[string]any{"fixture": true}
	case "orderly-ack-null-meta":
		ack["_meta"] = nil
	case "orderly-ack-invalid-meta":
		ack["_meta"] = []any{}
	case "orderly-wrong-id":
		return dshFixtureReply(id+1, ack)
	case "orderly-rejected":
		return dshFixtureWrite(map[string]any{
			"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32603, "message": "private-close-refusal"},
		})
	case "orderly-permission":
		return dshFixtureWrite(map[string]any{
			"jsonrpc": "2.0", "id": 17, "method": "session/request_permission",
			"params": map[string]any{
				"sessionId": orderlyFixtureSession,
				"toolCall":  map[string]string{"toolCallId": "orderly-tool", "title": "Unexpected tool"},
				"options":   []map[string]string{{"optionId": "allow", "name": "Allow", "kind": "allow_once"}},
			},
		})
	}
	return dshFixtureReply(id, ack)
}

func orderlyFixture(t *testing.T, scenario string) (*Peer, Session, string) {
	t.Helper()
	config, journal := fixtureConfig(t, "orderly-"+scenario)
	peer, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = peer.Close() })
	session, err := peer.NewSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return peer, session, journal
}

func TestCloseOrderlyRequiresAdvertisedOperation(t *testing.T) {
	peer, session, journal := orderlyFixture(t, "unadvertised")
	if peer.Info().AgentCapabilities.Session.Close {
		t.Fatal("null capability admitted close")
	}
	if _, err := session.CloseOrderly(t.Context()); !errors.Is(err, ErrUnsupported) || peer.Err() != nil {
		t.Fatal(err, peer.Err())
	}
	assertDshFixtureMethods(t, journal, "initialize", "session/new")
}

func TestCloseOrderlyClaimsSessionAndVerifiesNaturalExit(t *testing.T) {
	peer, session, journal := orderlyFixture(t, "close-busy")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := session.CloseOrderly(ctx); !errors.Is(err, context.Canceled) || peer.Err() != nil {
		t.Fatal(err, peer.Err())
	}
	assertDshFixtureMethods(t, journal, "initialize", "session/new")
	done := startOrderlyAttempt(t.Context(), session)
	awaitConfigJournal(t, journal, "session/close")
	if _, err := session.CloseOrderly(t.Context()); !errors.Is(err, ErrSessionBusy) {
		t.Fatal("second close was admitted", err)
	}
	if _, err := session.PromptText(t.Context(), "unexpected prompt"); !errors.Is(err, ErrSessionBusy) {
		t.Fatal("prompt was admitted during close", err)
	}
	if _, err := session.SetConfigOption(t.Context(), "unexpected", "config"); !errors.Is(err, ErrSessionBusy) {
		t.Fatal("configuration was admitted during close", err)
	}
	continueConfigFixture(t, journal)
	out := <-done
	if out.err != nil || !out.status.TreeStopped || !out.status.TreeExitedNaturally || out.status.Canceled || out.status.ExitCode != 0 {
		t.Fatal(out)
	}
	if status, err := peer.Close(); err != nil || status != out.status {
		t.Fatal("cleanup was not idempotent", status, err)
	}
	assertDshFixtureMethods(t, journal, "initialize", "session/new", "session/close")
}

func TestCloseOrderlyDoesNotInterruptPendingPrompt(t *testing.T) {
	_, session, journal := orderlyFixture(t, "prompt-busy")
	done := make(chan error, 1)
	go func() {
		_, err := session.PromptText(t.Context(), "explicit prompt")
		done <- err
	}()
	awaitConfigJournal(t, journal, "session/prompt")
	if _, err := session.CloseOrderly(t.Context()); !errors.Is(err, ErrSessionBusy) {
		t.Fatal(err)
	}
	assertDshFixtureMethods(t, journal, "initialize", "session/new", "session/prompt")
	continueConfigFixture(t, journal)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if status, err := session.CloseOrderly(t.Context()); err != nil || !status.TreeExitedNaturally {
		t.Fatal(status, err)
	}
	assertDshFixtureMethods(t, journal, "initialize", "session/new", "session/prompt", "session/close")
}

func TestCloseOrderlyIgnoresValidResponseMetadata(t *testing.T) {
	for _, name := range []string{"ack-meta", "ack-null-meta"} {
		t.Run(name, func(t *testing.T) {
			_, session, journal := orderlyFixture(t, name)
			status, err := session.CloseOrderly(t.Context())
			if err != nil || !status.TreeExitedNaturally || !status.TreeStopped {
				t.Fatal(status, err)
			}
			assertDshFixtureMethods(t, journal, "initialize", "session/new", "session/close")
		})
	}
}

func TestCloseOrderlyFailsClosedWithoutRequiredEvidence(t *testing.T) {
	for _, name := range []string{"exit-without-ack", "malformed-ack", "ack-invalid-meta", "wrong-id", "rejected", "nonzero-exit", "missing-ack", "permission"} {
		t.Run(name, func(t *testing.T) {
			_, session, journal := orderlyFixture(t, name)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := startOrderlyAttempt(ctx, session)
			if name == "missing-ack" {
				awaitConfigJournal(t, journal, "session/close")
				cancel()
			}
			out := <-done
			status, err := out.status, out.err
			if !errors.Is(err, ErrOrderlyCloseUnconfirmed) || !status.TreeStopped {
				t.Fatal(status, err)
			}
			if name == "missing-ack" && (!status.Canceled || status.TreeExitedNaturally || !errors.Is(err, context.Canceled)) {
				t.Fatal("forced cleanup counted as natural exit", status, err)
			}
			if name == "nonzero-exit" && status.ExitCode != 42 {
				t.Fatal("missing real process exit code", status)
			}
			if (name == "malformed-ack" || name == "ack-invalid-meta" || name == "wrong-id") && !errors.Is(err, ErrProtocol) {
				t.Fatal("lost protocol failure", err)
			}
			if name == "rejected" && !isRPCRejection(err) {
				t.Fatal("lost typed native rejection", err)
			}
			if name == "permission" && !errors.Is(err, ErrUnsupportedUpdate) {
				t.Fatal("permission request while closing was not rejected", err)
			}
			assertDshFixtureMethods(t, journal, "initialize", "session/new", "session/close")
		})
	}
}

func TestCloseOrderlyConcurrentHostTeardownIsUnconfirmed(t *testing.T) {
	peer, session, journal := orderlyFixture(t, "host-teardown")
	done := startOrderlyAttempt(t.Context(), session)
	awaitConfigJournal(t, journal, "session/close")
	status, _ := peer.Close()
	out := <-done
	if out.status != status || !status.TreeStopped || !status.Canceled || status.TreeExitedNaturally ||
		!errors.Is(out.err, ErrOrderlyCloseUnconfirmed) {
		t.Fatal(status, out)
	}
	assertDshFixtureMethods(t, journal, "initialize", "session/new", "session/close")
}

func TestCloseOrderlyAckAndEOFDoNotProveExit(t *testing.T) {
	_, session, journal := orderlyFixture(t, "exit-stuck")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := startOrderlyAttempt(ctx, session)
	awaitConfigJournal(t, filepath.Join(filepath.Dir(journal), "continue"), "stdin EOF")
	cancel()
	out := <-done
	if !out.status.TreeStopped || !out.status.Canceled || out.status.TreeExitedNaturally ||
		!errors.Is(out.err, ErrOrderlyCloseUnconfirmed) || !errors.Is(out.err, context.Canceled) {
		t.Fatal(out)
	}
	assertDshFixtureMethods(t, journal, "initialize", "session/new", "session/close")
}
