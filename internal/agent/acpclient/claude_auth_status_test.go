package acpclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"testing"
)

func openClaudeAuthFixture(t *testing.T, scenario string) (*Peer, string) {
	t.Helper()
	config, journal := claudeFixtureConfig(t, scenario)
	config.AllowClaudeAuthStatusNotifications = true
	peer, err := Open(t.Context(), config)
	assertClaudeAuthPayloadDiscarded(t, err)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close() })
	return peer, journal
}

func TestClaudeACPV1AuthNoticesPreserveCorrelatedRejection(t *testing.T) {
	t.Run("session-auth-required", func(t *testing.T) {
		peer, journal := openClaudeAuthFixture(t, "auth-status-session-rejected")
		session, err := peer.NewSession(t.Context())
		assertClaudeAuthRejection(t, err, -32000)
		if session.ID() != "" || peer.Err() != nil {
			t.Fatal("known auth rejection allocated a session or failed the transport")
		}
		assertStatusJournal(t, journal, "initialize", "session/new")
	})
	for _, tc := range []struct {
		scenario string
		code     int
	}{
		{"auth-status-prompt-rejected", -32000},
		{"auth-status-prompt-forbidden", 403},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			peer, session, journal := openClaudeAuthPrompt(t, tc.scenario)
			result, err := session.PromptText(t.Context(), "Fixture authentication failure")
			assertClaudeAuthRejection(t, err, tc.code)
			if result != (PromptResult{}) || peer.Err() != nil {
				t.Fatal("known Prompt rejection produced a terminal or failed the transport")
			}
			updates, err := session.Updates()
			if err != nil || updates.Gap || updates.Ended || len(updates.Facts) != 3 || !claudeUsagePrefixMatches(updates) {
				t.Fatal("known Prompt rejection changed the stream prefix")
			}
			assertClaudeAuthPayloadDiscarded(t, err, peer.Info(), updates)
			assertStatusJournal(t, journal, "initialize", "session/new", "session/set_config_option", "session/prompt")
		})
	}
}

func TestClaudeACPV1AuthNoticesDoNotResolveLostOperations(t *testing.T) {
	t.Run("session", func(t *testing.T) {
		peer, journal := openClaudeAuthFixture(t, "auth-status-session-disconnect")
		session, err := peer.NewSession(t.Context())
		assertClaudeAuthPayloadDiscarded(t, err, peer.Info())
		var failure *SessionCreationError
		if session.ID() != "" || !errors.Is(err, ErrOutcomeUnknown) || !errors.Is(err, ErrDisconnected) ||
			!errors.As(err, &failure) || failure.NativeSessionID != "" || !failure.Process.TreeStopped {
			t.Fatal("status was mistaken for an allocation receipt, or stop proof was lost:", err)
		}
		assertStatusJournal(t, journal, "initialize", "session/new")
	})
	t.Run("prompt", func(t *testing.T) {
		peer, session, journal := openClaudeAuthPrompt(t, "auth-status-prompt-disconnect")
		result, err := session.PromptText(t.Context(), "Fixture lost Prompt response")
		assertClaudeAuthPayloadDiscarded(t, err, peer.Info(), result)
		var failure *PromptError
		if result != (PromptResult{}) || !errors.Is(err, ErrOutcomeUnknown) || !errors.Is(err, ErrDisconnected) ||
			!errors.As(err, &failure) || !failure.Process.TreeStopped {
			t.Fatal("status was mistaken for a Prompt terminal or stop proof was lost:", err)
		}
		updates, err := session.Updates()
		assertClaudeAuthPayloadDiscarded(t, err, updates)
		if err != nil || !updates.Gap || !updates.Ended || !updates.Process.TreeStopped ||
			len(updates.Facts) != 3 || !claudeUsagePrefixMatches(updates) {
			t.Fatal("lost Prompt did not retain its accepted stream prefix and stopped-process evidence")
		}
		assertStatusJournal(t, journal, "initialize", "session/new", "session/set_config_option", "session/prompt")
	})
}

func TestClaudeACPV1AuthNoticesRequireSuccessfulInitialize(t *testing.T) {
	config, journal := claudeFixtureConfig(t, "auth-status-before-initialize")
	config.AllowClaudeAuthStatusNotifications = true
	peer, err := Open(t.Context(), config)
	assertClaudeAuthPayloadDiscarded(t, err)
	if peer != nil {
		peer.Close()
		t.Fatal("status before handshake returned a Peer")
	}
	var failure *InitializationError
	if !errors.Is(err, ErrProtocol) || !errors.Is(err, ErrOutcomeUnknown) ||
		!errors.As(err, &failure) || !failure.Process.TreeStopped {
		t.Fatal("status before handshake did not trigger the protocol fence:", err)
	}
	assertStatusJournal(t, journal, "initialize")
}

func TestClaudeACPV1AuthNoticesStillRejectInvalidFrames(t *testing.T) {
	for _, tc := range []struct {
		scenario string
		cause    error
	}{
		{"auth-status-id", ErrUnsupportedUpdate},
		{"auth-status-result-envelope", ErrUnsupportedUpdate},
		{"auth-status-invalid-version", ErrProtocol},
		{"auth-status-type", ErrProtocol},
		{"auth-status-missing-state", ErrProtocol},
		{"auth-status-invalid-meta", ErrProtocol},
		{"auth-status-legacy-shape", ErrProtocol},
		{"auth-status-duplicate-key", ErrProtocol},
		{"auth-status-unknown-method", ErrUnsupportedUpdate},
		{"auth-status-oversized", ErrDisconnected},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			peer, journal := openClaudeAuthFixture(t, tc.scenario)
			session, err := peer.NewSession(t.Context())
			assertClaudeAuthPayloadDiscarded(t, err, peer.Info(), session.ID())
			var failure *SessionCreationError
			if session.ID() != "" || !errors.Is(err, tc.cause) || !errors.Is(err, ErrOutcomeUnknown) ||
				!errors.As(err, &failure) || failure.NativeSessionID != "" || !failure.Process.TreeStopped {
				t.Fatal("invalid frame was accepted or lost cleanup evidence:", err)
			}
			assertStatusJournal(t, journal, "initialize", "session/new")
			raw, err := os.ReadFile(journal)
			if err != nil || bytes.Contains(raw, []byte(claudePrivateAuth)) {
				t.Fatal("invalid frame test could not verify a private wire trace")
			}
		})
	}
}

func openClaudeAuthPrompt(t *testing.T, scenario string) (*Peer, Session, string) {
	t.Helper()
	peer, journal := openClaudeAuthFixture(t, scenario)
	session, err := peer.NewSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.SetConfigOption(t.Context(), "mode", "default"); err != nil {
		t.Fatal(err)
	}
	return peer, session, journal
}

func assertClaudeAuthRejection(t *testing.T, err error, code int) {
	t.Helper()
	assertClaudeAuthPayloadDiscarded(t, err, err)
	var rejection *RPCError
	if !errors.As(err, &rejection) || errors.Is(err, ErrOutcomeUnknown) || rejection.Code != code ||
		rejection.Message != "fixture refusal" || string(rejection.Data) != `{"reason":"fixture-reason"}` {
		t.Fatal("RPC error code or private details changed")
	}
}

func assertClaudeAuthPayloadDiscarded(t *testing.T, err error, values ...any) {
	t.Helper()
	if err != nil {
		values = append(values, err.Error())
	}
	raw, encodeErr := json.Marshal(values)
	if encodeErr != nil || bytes.Contains(raw, []byte(claudePrivateAuth)) {
		t.Fatal("auth payload affected diagnostics, state, or serialized results")
	}
}
