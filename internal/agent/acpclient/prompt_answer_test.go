package acpclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
)

func promptAnswerFixtureReply(scenario string, id int) {
	chunk := func(session, kind, text string) {
		printUpdateFixture(session, map[string]any{"sessionUpdate": kind, "content": map[string]string{"type": "text", "text": text}})
	}
	switch scenario {
	case "prompt-answer-ordered":
		chunk("native-session", "user_message_chunk", "private-user-echo")
		chunk("native-session", "agent_message_chunk", "private-answer-前")
		chunk("native-session", "agent_thought_chunk", "private-thought")
		chunk("native-session", "agent_message_chunk", "后")
	case "prompt-answer-exact", "prompt-answer-over-size":
		chunk("native-session", "agent_message_chunk", strings.Repeat("x", maxPromptAnswerBytes/2))
		chunk("native-session", "agent_message_chunk", strings.Repeat("y", maxPromptAnswerBytes/2))
		if scenario == "prompt-answer-over-size" {
			chunk("native-session", "agent_message_chunk", "private-overflow")
		}
	case "prompt-answer-empty":
		chunk("native-session", "agent_thought_chunk", "private-thought")
	case "prompt-answer-blank":
		chunk("native-session", "agent_message_chunk", " \n\t")
	case "prompt-answer-wrong-session":
		chunk("native-session", "agent_message_chunk", "private-prefix")
		chunk("different-session", "agent_message_chunk", "private-wrong-session")
	case "prompt-answer-malformed":
		chunk("native-session", "agent_message_chunk", "private-prefix")
		printUpdateFixture("native-session", map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": 42}})
	default:
		os.Exit(18)
	}
	fmt.Printf("{\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":{\"stopReason\":\"end_turn\"}}\n", id)
	if scenario == "prompt-answer-ordered" {
		chunk("native-session", "agent_message_chunk", "private-after-terminal")
	}
}

func TestPromptTextAnswerUsesOnlyCurrentValidatedAgentText(t *testing.T) {
	_, s, journal := promptFixture(t, "answer-ordered")
	result, text, err := s.PromptTextAnswer(t.Context(), "private-input")
	if err != nil || text != "private-answer-前后" || result.LocalRequestID != 3 ||
		result.Evidence != "rpc_terminal" || result.StopReason != "end_turn" {
		t.Fatal("unexpected strict prompt output", result, err)
	}
	metadata := awaitUpdates(t, s, 5)
	raw, err := json.Marshal(struct {
		Receipt PromptResult
		Updates UpdateSnapshot
	}{result, metadata})
	if err != nil || strings.Contains(string(raw), "private-") {
		t.Fatal("prompt content leaked to general update metadata or receipt")
	}
	sent, err := os.ReadFile(journal)
	if err != nil || strings.Count(string(sent), "session/prompt") != 1 {
		t.Fatal("answer path did not write exactly one prompt")
	}
}

func TestPromptAnswerFreezesAtReceiptWhilePromptRemainsPending(t *testing.T) {
	capture, err := newUpdateCapture()
	if err != nil {
		t.Fatal(err)
	}
	peer := &Peer{sessionReady: true, sessionID: "native-session", updates: capture}
	receive := func(raw []byte) {
		t.Helper()
		if err := peer.receive(raw); err != nil {
			t.Fatal(err)
		}
	}
	chunk := func(text string) {
		receive(fmt.Appendf(nil, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"native-session",
			"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":%q}}}}`, text))
	}
	chunk("idle")
	answer := &promptAnswer{}
	pending := &pendingPrompt{id: 3, replies: make(chan promptReply, 1), answer: answer}
	peer.prompt = pending
	chunk("answer")
	receive([]byte(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`))
	chunk("late")
	if peer.prompt != pending || !pending.received || string(answer.text) != "answer" || capture.accepted != 3 {
		t.Fatal("idle or late text changed the captured answer or lost general metadata")
	}
}

func TestPromptTextAnswerBoundAndMissingText(t *testing.T) {
	for _, scenario := range []string{"exact", "over-size", "empty", "blank"} {
		t.Run(scenario, func(t *testing.T) {
			_, s, _ := promptFixture(t, "answer-"+scenario)
			result, text, err := s.PromptTextAnswer(t.Context(), "ask once")
			if result.Evidence != "rpc_terminal" || result.StopReason != "end_turn" {
				t.Fatal("answer capture discarded the correlated terminal", result, err)
			}
			if scenario == "exact" {
				want := strings.Repeat("x", maxPromptAnswerBytes/2) + strings.Repeat("y", maxPromptAnswerBytes/2)
				if err != nil || text != want {
					t.Fatal("did not retain the exact bounded answer", err)
				}
			} else if len(text) != 0 || !errors.Is(err, ErrOutcomeUnknown) || strings.Contains(err.Error(), "private-") {
				t.Fatal("incomplete private answer escaped", err)
			}
		})
	}
}

func TestPromptTextAnswerSuppressesBodyOnTransportAndUpdateFaults(t *testing.T) {
	for _, scenario := range []string{"disconnect", "wrong-id", "overflow", "answer-wrong-session", "answer-malformed"} {
		t.Run(scenario, func(t *testing.T) {
			_, s, _ := promptFixture(t, scenario)
			_, text, err := s.PromptTextAnswer(t.Context(), "ask once")
			if len(text) != 0 || !errors.Is(err, ErrOutcomeUnknown) || strings.Contains(err.Error(), "private-") {
				t.Fatal("uncertain or faulty prompt leaked collected text", err)
			}
		})
	}

	t.Run("pending permission", func(t *testing.T) {
		_, s, _ := permissionFixture(t, "pending-terminal")
		result, text, err := s.PromptTextAnswer(t.Context(), "ask once")
		if result.StopReason != "end_turn" || len(text) != 0 || !errors.Is(err, ErrPermissionUnresolved) || !errors.Is(err, ErrOutcomeUnknown) {
			t.Fatal("permission fault was allowed to settle an answer", result, err)
		}
	})

	t.Run("non-success terminal", func(t *testing.T) {
		_, s, _ := promptFixture(t, "normal")
		result, text, err := s.PromptTextAnswer(t.Context(), "reason:refusal")
		if result.StopReason != "refusal" || text != "" || err != nil {
			t.Fatal("native refusal was changed or exposed collected text", result, err)
		}
	})
}

func TestPreflightTextPromptWireLimit(t *testing.T) {
	for _, text := range []string{"", "\xff", strings.Repeat("a", maxPromptTextBytes+1), strings.Repeat("<", maxPromptTextBytes)} {
		if !errors.Is(PreflightTextPrompt(text), ErrInvalidPrompt) {
			t.Fatal("accepted invalid or wire-oversized prompt")
		}
	}
	if err := PreflightTextPrompt(strings.Repeat("a", maxPromptTextBytes)); err != nil {
		t.Fatal("rejected bounded text within the wire cap", err)
	}
	session := strings.Repeat("<", maxSessionIDBytes)
	limit := (maxFrameBytes - len(encodeTextPrompt(math.MaxInt64, session, ""))) / 6
	if PreflightTextPrompt(strings.Repeat("<", limit)) != nil ||
		!errors.Is(PreflightTextPrompt(strings.Repeat("<", limit+1)), ErrInvalidPrompt) {
		t.Fatal("preflight did not reserve JSON expansion for the maximum session and request IDs")
	}
}
