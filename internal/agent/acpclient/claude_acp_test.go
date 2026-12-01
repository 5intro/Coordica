package acpclient

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestClaudeACPV1SessionAndExplicitPermissionFixture(t *testing.T) {
	peer, journal := openClaudeAuthFixture(t, "supported-session-frames")
	info := peer.Info()
	caps := info.AgentCapabilities
	if info.ProtocolVersion != 1 || info.AgentInfo == nil ||
		info.AgentInfo.Name != "@agentclientprotocol/claude-agent-acp" || info.AgentInfo.Version != "0.113.0" ||
		!caps.LoadSession || !caps.Prompt.Image || !caps.Prompt.EmbeddedContext ||
		!caps.MCP.HTTP || !caps.MCP.SSE || len(info.AuthMethods) != 0 {
		t.Fatalf("unexpected v1 handshake declarations: %+v", info)
	}
	session, err := peer.NewSession(t.Context())
	if err != nil || session.ID() != claudeFixtureSessionID {
		t.Fatal("session allocation:", session.ID(), err)
	}
	if _, err := peer.LoadSession(t.Context(), session.ID()); !errors.Is(err, ErrUnsupported) {
		t.Fatal("advertised Load became callable:", err)
	}
	assertClaudeFixtureMode(t, session, "auto")
	if selected, err := session.SetConfigOption(t.Context(), "mode", "default"); err != nil || selected.Evidence != "native_reported" {
		t.Fatal("explicit mode confirmation:", selected, err)
	}
	assertClaudeFixtureMode(t, session, "default")

	turn := startPermissionTurn(session, nil)
	// The fifth retained update follows the auth and metadata notices while permission is pending.
	awaitUpdates(t, session, 5)
	pending, err := session.PermissionRequests()
	if err != nil || len(pending) != 1 {
		t.Fatal("auth notices changed the permission inbox:", err)
	}
	request := pending[0]
	assertClaudeAuthPayloadDiscarded(t, err, request.ID(), request.ToolCall(), request.Options())
	select {
	case <-turn:
		t.Fatal("auth notices completed a Prompt with a pending permission")
	default:
	}
	beforeApproval := []UpdateFact{
		{Sequence: 1, Kind: "available_commands_update"},
		{Sequence: 2, Kind: "current_mode_update"},
		{Sequence: 3, Kind: "agent_message_chunk", TextBytes: int64(len(claudeFixtureFirstChunk))},
		{Sequence: 4, Kind: "tool_call", ToolCallID: claudeFixtureToolID, State: "pending"},
		{Sequence: 5, Kind: "agent_message_chunk", TextBytes: int64(len("Awaiting decision."))},
	}
	assertClaudeFixtureUpdates(t, session, beforeApproval)
	assertClaudeFixtureRejection(t, session, request, journal)
	if first := awaitPermissionTurn(t, turn); first.err != nil ||
		first.result.StopReason != "end_turn" || first.result.Evidence != "rpc_terminal" || first.result.LocalRequestID != 4 {
		t.Fatal("unexpected first turn terminal:", first)
	}
	if _, err := session.SelectPermission(t.Context(), request, "reject"); !errors.Is(err, ErrStalePermission) {
		t.Fatal("completed permission handle remained selectable:", err)
	}
	second, err := session.PromptText(t.Context(), "Continue in the same fixture session")
	if err != nil || second.StopReason != "end_turn" || second.Evidence != "rpc_terminal" || second.LocalRequestID != 5 {
		t.Fatal("unexpected second turn terminal:", second, err)
	}
	assertClaudeFixtureUpdates(t, session, append(beforeApproval,
		UpdateFact{Sequence: 6, Kind: "agent_message_chunk", TextBytes: int64(len(claudeFixtureLastChunk))},
		UpdateFact{Sequence: 7, Kind: "agent_message_chunk", TextBytes: int64(len("Same session."))},
	))
	updates, _ := session.Updates()
	options, _ := session.ConfigOptions()
	permissions, _ := session.PermissionRequests()
	if len(permissions) != 0 {
		t.Fatal("completed Prompt still has pending permissions")
	}
	assertClaudeAuthPayloadDiscarded(t, peer.Err(), peer.Info(), updates, options, permissions)
	assertSessionInfoPrivate(t, updates, peer.Err())
	if err := peer.Err(); err != nil {
		t.Fatal("completed fixture had an ACP transport failure:", err)
	}
	if status, err := peer.Close(); !status.TreeStopped {
		t.Fatal("owned fixture did not stop:", status, err)
	}
	replies := permissionJournalReplies(t, journal)
	if len(replies) != 1 || string(replies[0].ID) != "101" || string(replies[0].Result.Outcome["optionId"]) != `"reject"` {
		t.Fatal("fixture did not get exactly one correlated native rejection")
	}
}

func assertClaudeFixtureMode(t *testing.T, session Session, value string) {
	t.Helper()
	snapshot, err := session.ConfigOptions()
	if err != nil || !snapshot.Available || snapshot.SessionID != session.ID() ||
		len(snapshot.Options) != 1 || snapshot.Options[0].ID != "mode" || snapshot.Options[0].CurrentValue != value {
		t.Fatal("unexpected reported mode:", snapshot, err)
	}
}

func assertClaudeFixtureUpdates(t *testing.T, session Session, want []UpdateFact) {
	t.Helper()
	updates, err := session.Updates()
	if err != nil || updates.Gap || updates.SessionID != session.ID() || !slices.Equal(updates.Facts, want) {
		t.Fatal("unexpected session update metadata:", updates, err)
	}
}

func assertClaudeFixtureRejection(t *testing.T, session Session, request PermissionRequest, journal string) {
	t.Helper()
	options := request.Options()
	if string(request.ID()) != "101" || len(options) != 2 ||
		options[0].ID != "allow-once" || options[0].Kind != "allow_once" ||
		options[1].ID != "reject" || options[1].Kind != "reject_once" {
		t.Fatal("unexpected native permission choices", options)
	}
	if _, err := session.SelectPermission(t.Context(), request, "reject_once"); !errors.Is(err, ErrInvalidPermissionAnswer) {
		t.Fatal("permission kind was accepted as an option ID:", err)
	}
	if replies := permissionJournalReplies(t, journal); len(replies) != 0 {
		t.Fatal("permission was answered without selecting an offered option")
	}
	receipt, err := session.SelectPermission(t.Context(), request, options[1].ID)
	if err != nil || !receipt.Written || receipt.Outcome != "selected" || receipt.Evidence != "local_write" {
		t.Fatal("unexpected explicit reply receipt:", receipt, err)
	}
}

// Each notification is isolated so the earlier legacy frame cannot mask the
// ACP frame's behavior. Neither status is a session/new reply or login trigger.
func TestClaudeACPV1AuthStatusBlocksSessionFixture(t *testing.T) {
	for _, scenario := range []string{"legacy-auth-status", "acp-auth-status"} {
		t.Run(scenario, func(t *testing.T) {
			config, journal := claudeFixtureConfig(t, scenario)
			peer, err := Open(t.Context(), config)
			if err != nil {
				t.Fatal("handshake:", err)
			}
			defer peer.Close()
			session, err := peer.NewSession(t.Context())
			var failure *SessionCreationError
			if session.ID() != "" || !errors.Is(err, ErrUnsupportedUpdate) ||
				!errors.Is(err, ErrOutcomeUnknown) || !errors.As(err, &failure) || !failure.Process.TreeStopped {
				t.Fatal("unsupported auth notification did not fence uncertain allocation:", session.ID(), err)
			}
			raw, err := os.ReadFile(journal)
			if err != nil || bytes.Count(raw, []byte{'\n'}) != 2 ||
				!bytes.Contains(raw, []byte(`"method":"initialize"`)) || !bytes.Contains(raw, []byte(`"method":"session/new"`)) {
				t.Fatal("unexpected login, fallback, or additional native call:", string(raw), err)
			}
		})
	}
}

func openClaudeUsageFixture(t *testing.T, scenario string) (*Peer, Session, string) {
	t.Helper()
	config, journal := claudeFixtureConfig(t, scenario)
	peer, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close() })
	session, err := peer.NewSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.SetConfigOption(t.Context(), "mode", "default"); err != nil {
		t.Fatal(err)
	}
	return peer, session, journal
}

func TestClaudeACPV1UsageUpdateWaitsForTerminalFixture(t *testing.T) {
	peer, session, journal := openClaudeUsageFixture(t, "usage-update")
	done := startCancelable(session, t.Context(), "Fixture usage before terminal", nil)
	snapshot := awaitUpdates(t, session, 4)
	if snapshot.Gap || snapshot.Ended || snapshot.Process.TreeStopped || !claudeUsagePrefixMatches(snapshot) ||
		snapshot.Facts[3].Kind != "usage_update" || snapshot.Facts[3].Sequence != 4 || snapshot.Facts[3].Usage == nil ||
		*snapshot.Facts[3].Usage != (ContextUsage{7, 100000}) {
		t.Fatalf("valid usage lost observations or ended the session: %+v", snapshot)
	}
	select {
	case out := <-done:
		t.Fatalf("usage settled the prompt before its original response: %+v", out)
	default:
	}
	if _, err := session.PromptText(t.Context(), "must-not-start"); !errors.Is(err, ErrPromptBusy) {
		t.Fatalf("usage released the prompt slot: %v", err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(journal), "continue"), []byte("terminal"), 0600); err != nil {
		t.Fatal(err)
	}
	out := awaitCancelable(t, done)
	if out.err != nil || out.result.LocalRequestID != 4 || out.result.StopReason != "end_turn" || out.result.Evidence != "rpc_terminal" || peer.Err() != nil {
		t.Fatalf("expected the original Claude fixture terminal: %+v, peer error: %v", out, peer.Err())
	}
	assertStatusJournal(t, journal, "initialize", "session/new", "session/set_config_option", "session/prompt")
}

func TestClaudeACPV1MalformedUsagePreservesUnknownPromptFixture(t *testing.T) {
	_, session, journal := openClaudeUsageFixture(t, "malformed-usage-update")
	result, err := session.PromptText(t.Context(), "Fixture usage before terminal")
	var failure *PromptError
	if result.Evidence != "" || result.StopReason != "" || !errors.Is(err, ErrProtocol) ||
		!errors.Is(err, ErrOutcomeUnknown) || !errors.As(err, &failure) || !failure.Process.TreeStopped {
		t.Fatal("malformed usage did not fence the unknown Prompt outcome:", result, err)
	}
	snapshot, err := session.Updates()
	if err != nil || !snapshot.Gap || !snapshot.Ended || !snapshot.Process.TreeStopped ||
		len(snapshot.Facts) != 3 || !claudeUsagePrefixMatches(snapshot) {
		t.Fatal("malformed usage hid the stream gap or accepted prefix:", snapshot, err)
	}
	assertStatusJournal(t, journal, "initialize", "session/new", "session/set_config_option", "session/prompt")
}

func claudeUsagePrefixMatches(snapshot UpdateSnapshot) bool {
	want := []UpdateFact{
		{Sequence: 1, Kind: "available_commands_update"},
		{Sequence: 2, Kind: "current_mode_update"},
		{Sequence: 3, Kind: "agent_message_chunk", TextBytes: int64(len(claudeFixtureFirstChunk))},
	}
	return len(snapshot.Facts) >= len(want) && slices.Equal(snapshot.Facts[:len(want)], want)
}
