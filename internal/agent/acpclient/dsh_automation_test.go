package acpclient

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestV03V04V06DshAutomationACPFixtureSubset(t *testing.T) {
	peer, session, journal := openDshAutomationFixture(t, "subset")
	if _, err := peer.LoadSession(t.Context(), session.ID()); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("dsh resume declaration enabled a different native operation: %v", err)
	}
	verifyDshFixtureOptions(t, session)
	verifyDshFixturePermission(t, session, journal)
	verifyDshFixtureCancellation(t, session)
	if status, err := peer.Close(); !status.TreeStopped {
		t.Fatalf("fixture process still running: %+v %v", status, err)
	}
	assertDshFixtureMethods(t, journal, "initialize", "session/new", "session/set_config_option", "session/set_config_option",
		"session/set_config_option", "session/prompt", "permission-reply", "session/prompt", "session/cancel", "session/prompt")
}

func TestV05DshAutomationACPFixtureUsageWaitsForTerminal(t *testing.T) {
	peer, session, journal := openDshAutomationFixture(t, "usage")
	done := startCancelable(session, t.Context(), "usage", nil)
	updates := awaitUpdates(t, session, 2)
	if updates.Gap || updates.Ended || updates.Process.TreeStopped || updates.Facts[0].Kind != "agent_thought_chunk" ||
		updates.Facts[1].Kind != "usage_update" || updates.Facts[1].Usage == nil || *updates.Facts[1].Usage != (ContextUsage{16, 4096}) {
		t.Fatalf("expected independent usage observation while waiting for terminal: %+v", updates)
	}
	updates.Facts[1].Usage.Used = 0
	again := awaitUpdates(t, session, 2)
	if again.Facts[1].Usage == nil || again.Facts[1].Usage.Used != 16 {
		t.Fatal("snapshot modified retained usage")
	}
	select {
	case out := <-done:
		t.Fatalf("usage settled prompt before its native response: %+v", out)
	default:
	}
	if _, err := session.PromptText(t.Context(), "must-not-start"); !errors.Is(err, ErrPromptBusy) {
		t.Fatalf("usage released the active prompt slot: %v", err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(journal), "continue"), []byte("terminal"), 0600); err != nil {
		t.Fatal(err)
	}
	out := awaitCancelable(t, done)
	if out.err != nil || out.result.LocalRequestID != 3 || out.result.StopReason != "end_turn" || out.result.Evidence != "rpc_terminal" || peer.Err() != nil {
		t.Fatalf("expected the original prompt terminal: %+v, peer error: %v", out, peer.Err())
	}
	assertDshFixtureMethods(t, journal, "initialize", "session/new", "session/prompt")
}

func TestV05DshAutomationACPFixtureMalformedUsageStopsPeer(t *testing.T) {
	peer, session, journal := openDshAutomationFixture(t, "malformed-usage")
	result, err := session.PromptText(t.Context(), "usage")
	var failure *PromptError
	if result.Evidence != "" || !errors.Is(err, ErrOutcomeUnknown) || !errors.Is(err, ErrProtocol) ||
		!errors.As(err, &failure) || !failure.Process.TreeStopped || strings.Contains(err.Error(), "private-invalid-count") {
		t.Fatalf("malformed usage lost the unknown outcome or process-stop proof: %+v %v", result, err)
	}
	updates, err := session.Updates()
	if err != nil || !updates.Gap || !updates.Ended || !updates.Process.TreeStopped ||
		len(updates.Facts) != 1 || updates.Facts[0].Kind != "agent_thought_chunk" {
		t.Fatalf("unexpected snapshot after malformed usage: %+v %v", updates, err)
	}
	if !errors.Is(peer.Err(), ErrProtocol) {
		t.Fatalf("unexpected peer error: %v", peer.Err())
	}
	assertDshFixtureMethods(t, journal, "initialize", "session/new", "session/prompt")
}

func TestDshAutomationACPFixtureRejectsClaudeAuthStatusByDefault(t *testing.T) {
	for _, scenario := range []string{"legacy-auth-status", "acp-auth-status"} {
		t.Run(scenario, func(t *testing.T) {
			peer, session, journal := openDshAutomationFixture(t, scenario)
			result, err := session.PromptText(t.Context(), "auth-status")
			var failure *PromptError
			if result != (PromptResult{}) || !errors.Is(err, ErrOutcomeUnknown) || !errors.Is(err, ErrUnsupportedUpdate) ||
				!errors.As(err, &failure) || !failure.Process.TreeStopped {
				t.Fatalf("default dsh notification policy lost the unknown outcome or process-stop proof: %+v %v", result, err)
			}
			if !errors.Is(peer.Err(), ErrUnsupportedUpdate) {
				t.Fatalf("unexpected peer error: %v", peer.Err())
			}
			updates, err := session.Updates()
			if err != nil || !updates.Gap || updates.Reason != "unsupported_notification" || !updates.Ended ||
				!updates.Process.TreeStopped || len(updates.Facts) != 0 {
				t.Fatalf("unexpected snapshot after an unsupported auth notification: %+v %v", updates, err)
			}
			assertDshFixtureMethods(t, journal, "initialize", "session/new", "session/prompt")
		})
	}
}

func openDshAutomationFixture(t *testing.T, scenario string) (*Peer, Session, string) {
	t.Helper()
	t.Setenv("ACP_PARENT_FORBIDDEN", "excluded-from-child")
	config, journal := fixtureConfig(t, "dsh-automation-"+scenario)
	config.Args = []string{"--profile", "acp"}
	peer, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close() })
	info := peer.Info()
	if info.ProtocolVersion != 1 || info.AgentInfo == nil || *info.AgentInfo != (Implementation{Name: "deepseek-harness-acp", Version: "0.0.1"}) ||
		len(info.AuthMethods) != 0 || info.AgentCapabilities.LoadSession || !info.AgentCapabilities.MCP.HTTP || info.AgentCapabilities.Prompt.Image {
		t.Fatalf("unexpected dsh fixture declaration: %+v", info)
	}
	assertDshFixtureMethods(t, journal, "initialize")
	session, err := peer.NewSession(t.Context())
	if err != nil || session.ID() != dshFixtureSession {
		t.Fatalf("dsh fixture session allocation: %q %v", session.ID(), err)
	}
	return peer, session, journal
}

func verifyDshFixtureOptions(t *testing.T, session Session) {
	t.Helper()
	snapshot, err := session.ConfigOptions()
	if err != nil || !snapshot.Available || snapshot.Evidence != "native_reported" || len(snapshot.Options) != 2 {
		t.Fatalf("dsh fixture options: %+v %v", snapshot, err)
	}
	model, effort := snapshot.Options[0], snapshot.Options[1]
	if model.ID != "model" || model.CurrentValue != dshFixtureAlpha || len(model.Groups) != 1 || len(model.Groups[0].Options) != 2 ||
		model.Groups[0].Options[1].Value != dshFixtureBeta || effort.ID != "reasoning_effort" || effort.CurrentValue != "" ||
		len(effort.Choices) != 2 || effort.Choices[0].Value != "" {
		t.Fatalf("opaque route or provider default lost: %+v", snapshot.Options)
	}
	for _, choice := range []struct{ id, value string }{{"model", dshFixtureBeta}, {"reasoning_effort", "high"}, {"reasoning_effort", ""}} {
		receipt, err := session.SetConfigOption(t.Context(), choice.id, choice.value)
		if err != nil || !receipt.Confirmed || receipt.Evidence != "native_reported" {
			t.Fatalf("unexpected fixture response for %s=%q: %+v %v", choice.id, choice.value, receipt, err)
		}
	}
}

func verifyDshFixturePermission(t *testing.T, session Session, journal string) {
	t.Helper()
	done := startPermissionTurn(session, nil)
	request := awaitPermissions(t, session, 1)[0]
	updates := awaitUpdates(t, session, 2)
	if updates.Facts[0].Kind != "usage_update" || updates.Facts[1].Kind != "tool_call" {
		t.Fatalf("usage and pending tool observation were conflated: %+v", updates)
	}
	options := request.Options()
	if string(request.ID()) != "41" || string(request.ToolCall()) != `{"toolCallId":"fixture-call"}` ||
		len(options) != 2 || options[0].ID != "allow-once" || options[0].Kind != "allow_once" ||
		options[1].ID != "reject-once" || options[1].Kind != "reject_once" {
		t.Fatalf("unexpected one-shot options: %s %s %+v", request.ID(), request.ToolCall(), options)
	}
	if _, err := session.SelectPermission(t.Context(), request, "reject_once"); !errors.Is(err, ErrInvalidPermissionAnswer) ||
		len(permissionJournalReplies(t, journal)) != 0 {
		t.Fatalf("native kind or implicit answer was written as a choice: %v", err)
	}
	if receipt, err := session.SelectPermission(t.Context(), request, "reject-once"); err != nil || !receipt.Written || receipt.Evidence != "local_write" {
		t.Fatalf("expected a local write receipt: %+v %v", receipt, err)
	}
	if out := awaitPermissionTurn(t, done); out.err != nil || out.result.Evidence != "rpc_terminal" || out.result.StopReason != "end_turn" {
		t.Fatalf("original prompt did not finish: %+v", out)
	}
	updates = awaitUpdates(t, session, 4)
	if updates.Gap || updates.Facts[1].Kind != "tool_call" || updates.Facts[1].State != "in_progress" || updates.Facts[2].Kind != "tool_call_update" ||
		updates.Facts[2].State != "failed" || updates.Facts[3].Kind != "agent_message_chunk" {
		t.Fatalf("unexpected ordered update prefix: %+v", updates)
	}
	private, err := json.Marshal(updates)
	if err != nil || strings.Contains(string(private), "fixture-private") {
		t.Fatalf("tool input or result leaked into update metadata: %v", err)
	}
}

func verifyDshFixtureCancellation(t *testing.T, session Session) {
	t.Helper()
	signal := make(chan struct{})
	done := startCancelable(session, t.Context(), "held", signal)
	awaitUpdates(t, session, 5)
	close(signal)
	out := awaitCancelable(t, done)
	if out.err != nil || out.result.Evidence != "rpc_terminal" || out.result.StopReason != "cancelled" {
		t.Fatalf("cancel did not settle the original prompt: %+v", out)
	}
	updates := awaitUpdates(t, session, 5)
	if updates.Process.TreeStopped {
		t.Fatal("native prompt cancellation was recorded as process exit")
	}
	if next, err := session.PromptText(t.Context(), "after-cancel"); err != nil || next.StopReason != "end_turn" ||
		next.LocalRequestID != out.result.LocalRequestID+1 {
		t.Fatalf("same-session prompt after cancel: %+v %v", next, err)
	}
}

func assertDshFixtureMethods(t *testing.T, journal string, want ...string) {
	t.Helper()
	raw, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		var frame struct {
			Method string          `json:"method"`
			ID     json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal([]byte(line), &frame); err != nil || frame.Method == "session/cancel" && frame.ID != nil {
			t.Fatalf("unexpected request envelope: %q %v", line, err)
		}
		if frame.Method == "" {
			frame.Method = "permission-reply"
		}
		got = append(got, frame.Method)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("client method sequence = %v, want %v", got, want)
	}
}
