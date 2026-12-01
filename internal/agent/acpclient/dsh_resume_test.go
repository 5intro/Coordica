package acpclient

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDshACPResumeFromFixedStoreOnSecondPeer(t *testing.T) {
	store, dir := t.TempDir(), t.TempDir()
	first, firstJournal := openDshResumePeer(t, "create", store, dir)
	created, err := first.NewSession(t.Context())
	if err != nil || created.ID() == "" {
		t.Fatal("fixture creation", err)
	}
	if _, err := first.ResumeSession(t.Context(), created.ID()); !errors.Is(err, ErrSessionAllocated) {
		t.Fatal("resume reused the creation slot", err)
	}
	if status, err := first.Close(); !status.TreeStopped {
		t.Fatal("first local process tree did not stop", status, err)
	}
	assertDshFixtureMethods(t, firstJournal, "initialize", "session/new")

	second, journal := openDshResumePeer(t, "resume", store, dir)
	if !second.Info().AgentCapabilities.Session.Resume {
		t.Fatal("resume capability missing")
	}
	for _, invalid := range []string{"", "with space", "with\x00control", "invalid\xff", strings.Repeat("x", 513)} {
		if _, err := second.ResumeSession(t.Context(), invalid); !errors.Is(err, ErrProtocol) {
			t.Fatal("invalid target accepted", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := second.ResumeSession(ctx, created.ID()); !errors.Is(err, context.Canceled) {
		t.Fatal("pre-cancelled resume sent", err)
	}
	assertDshFixtureMethods(t, journal, "initialize")
	resumed, err := second.ResumeSession(t.Context(), created.ID())
	if err != nil || resumed.ID() != created.ID() || resumed.Directory() != created.Directory() || resumed.peer != second || resumed.epoch == created.epoch {
		t.Fatal("resume did not bind exact target to the second peer", err)
	}
	snapshot, err := resumed.ConfigOptions()
	if err != nil || snapshot.SessionID != created.ID() || !snapshot.Available || len(snapshot.Options) != 2 {
		t.Fatal("resume configuration report missing", snapshot, err)
	}
	if updates, err := resumed.Updates(); err != nil || len(updates.Facts) != 0 || updates.Gap {
		t.Fatal("unexpected recovery updates", updates, err)
	}
	assertResumeAttemptConsumed(t, second, created.ID())
	assertDshFixtureMethods(t, journal, "initialize", "session/resume")
	assertDshResumeTarget(t, journal, created.ID(), created.Directory())
	result, err := resumed.PromptText(t.Context(), "explicit next prompt")
	if err != nil || result.StopReason != "end_turn" || result.LocalRequestID != 3 {
		t.Fatal("explicit next prompt was not addressed to the resumed session", result, err)
	}
	if status, err := second.Close(); !status.TreeStopped {
		t.Fatal("second local process tree did not stop", status, err)
	}
	assertDshFixtureMethods(t, journal, "initialize", "session/resume", "session/prompt")
}

func TestDshACPResumeCapabilityGate(t *testing.T) {
	for _, scenario := range []string{"missing-capability", "null-capability"} {
		t.Run(scenario, func(t *testing.T) {
			peer, journal := openDshResumePeer(t, scenario, t.TempDir(), t.TempDir())
			if caps := peer.Info().AgentCapabilities; caps.Session.Resume || !caps.LoadSession {
				t.Fatal("load or a null advertisement activated resume", caps)
			}
			if _, err := peer.ResumeSession(t.Context(), dshFixtureSession); !errors.Is(err, ErrUnsupported) || peer.Err() != nil {
				t.Fatal("missing capability did not fail locally", err)
			}
			assertDshFixtureMethods(t, journal, "initialize")
		})
	}
	config, journal := dshResumeConfig(t, "bad-capability", t.TempDir(), t.TempDir())
	peer, err := Open(t.Context(), config)
	var failure *InitializationError
	if peer != nil || !errors.As(err, &failure) || !errors.Is(err, ErrProtocol) || !failure.Process.TreeStopped {
		t.Fatal("invalid capability did not fail initialization", err)
	}
	assertDshFixtureMethods(t, journal, "initialize")
}

func TestDshACPResumeAcceptsMatchingEcho(t *testing.T) {
	peer, journal := openDshResumePeer(t, "echo", t.TempDir(), t.TempDir())
	session, err := peer.ResumeSession(t.Context(), dshFixtureSession)
	if err != nil || session.ID() != dshFixtureSession {
		t.Fatal("matching optional echo was not accepted", err)
	}
	assertDshFixtureMethods(t, journal, "initialize", "session/resume")
}

func TestDshACPResumeRejectsNonUTF8DirectoryBeforeWire(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("test exercises arbitrary byte paths on Linux")
	}
	dir := filepath.Join(t.TempDir(), "invalid-\xff")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	peer, journal := openDshResumePeer(t, "echo", t.TempDir(), dir)
	if _, err := peer.ResumeSession(t.Context(), dshFixtureSession); !errors.Is(err, ErrProtocol) || peer.Err() != nil {
		t.Fatal("lossy directory encoding was not rejected locally", err)
	}
	assertDshFixtureMethods(t, journal, "initialize")
}

func TestDshACPResumeExplicitRejectionAndUncertainResponse(t *testing.T) {
	for _, scenario := range []string{"rejected", "disconnect", "wrong-id", "mismatched-id", "null-id", "bad-options", "null-result"} {
		t.Run(scenario, func(t *testing.T) {
			peer, journal := openDshResumePeer(t, scenario, t.TempDir(), t.TempDir())
			session, err := peer.ResumeSession(t.Context(), dshFixtureSession)
			if session.ID() != "" || err == nil || strings.Contains(err.Error(), "private-") {
				t.Fatal("failed resume published session or private detail", session.ID(), err)
			}
			if scenario == "rejected" {
				var rejection *RPCError
				if !errors.As(err, &rejection) || rejection.Code != -32602 || errors.Is(err, ErrOutcomeUnknown) || peer.Err() != nil {
					t.Fatal("valid refusal was not preserved", err)
				}
				assertResumeAttemptConsumed(t, peer, dshFixtureSession)
			} else {
				var failure *SessionResumeError
				cause := ErrProtocol
				if scenario == "disconnect" {
					cause = ErrDisconnected
				}
				if !errors.As(err, &failure) || !errors.Is(err, ErrOutcomeUnknown) || !errors.Is(err, cause) ||
					!failure.Process.TreeStopped || failure.RequestedSessionID != dshFixtureSession || peer.sessionID != "" {
					t.Fatal("uncertain resume lost cause, stop proof or target distinction", err)
				}
				if _, err := peer.NewSession(t.Context()); !errors.Is(err, ErrDisconnected) {
					t.Fatal("uncertain resume permitted replacement", err)
				}
			}
			assertDshFixtureMethods(t, journal, "initialize", "session/resume")
		})
	}
}

func TestDshACPResumeOnlyOneAttemptWhenConcurrentAndCancelled(t *testing.T) {
	peer, journal := openDshResumePeer(t, "hold", t.TempDir(), t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := peer.ResumeSession(ctx, dshFixtureSession)
		done <- err
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		raw, _ := os.ReadFile(journal)
		if strings.Contains(string(raw), "session/resume") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fixture never received resume")
		}
		time.Sleep(5 * time.Millisecond)
	}
	assertResumeAttemptConsumed(t, peer, dshFixtureSession)
	cancel()
	err := <-done
	var failure *SessionResumeError
	if !errors.As(err, &failure) || !errors.Is(err, ErrOutcomeUnknown) || !errors.Is(err, context.Canceled) || !failure.Process.TreeStopped {
		t.Fatal("in-flight cancellation lost uncertainty or stop evidence", err)
	}
	assertDshFixtureMethods(t, journal, "initialize", "session/resume")
}

func assertResumeAttemptConsumed(t *testing.T, peer *Peer, id string) {
	t.Helper()
	if _, err := peer.ResumeSession(t.Context(), id); !errors.Is(err, ErrSessionAllocated) {
		t.Fatal("resume could be retried", err)
	}
	if _, err := peer.NewSession(t.Context()); !errors.Is(err, ErrSessionAllocated) {
		t.Fatal("resume could fall back to allocation", err)
	}
	if _, err := peer.LoadSession(t.Context(), id); !errors.Is(err, ErrUnsupported) {
		t.Fatal("history load unexpectedly enabled", err)
	}
}

func assertDshResumeTarget(t *testing.T, journal, id, cwd string) {
	t.Helper()
	raw, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var frame dshFixtureFrame
		if json.Unmarshal([]byte(line), &frame) != nil || frame.Method != "session/resume" {
			continue
		}
		if frame.ID != 2 || frame.Params.SessionID != id || frame.Params.Cwd != cwd || frame.Params.MCPServers == nil || len(frame.Params.MCPServers) != 0 {
			t.Fatal("resume did not transmit exact target and empty MCP", frame)
		}
		return
	}
	t.Fatal("resume missing from outbound journal")
}

func openDshResumePeer(t *testing.T, scenario, store, dir string) (*Peer, string) {
	t.Helper()
	config, journal := dshResumeConfig(t, scenario, store, dir)
	peer, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close() })
	return peer, journal
}

func dshResumeConfig(t *testing.T, scenario, store, dir string) (Config, string) {
	t.Helper()
	config, journal := fixtureConfig(t, dshResumeFixturePrefix+scenario)
	config.Args = []string{"--profile", "acp"}
	config.Directory = dir
	config.Env = append(config.Env, "COORDICA_ACP_RESUME_STORE="+store)
	return config, journal
}
