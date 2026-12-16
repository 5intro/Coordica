package appserver

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// Turn pins a native thread/turn pair. The originating handle is immutable;
// durable Run ownership, single-writer policy and generation fencing remain
// application responsibilities. A handle does not prove a Turn is still active.
type Turn struct {
	thread Thread
	id     string
	status string
}

func (t Turn) ID() string            { return t.id }
func (t Turn) ThreadID() string      { return t.thread.id }
func (t Turn) InitialStatus() string { return t.status }

const textTurnMethod = "turn/start"

// PreflightTextTurn reserves room for the largest valid encoded thread and
// request IDs before a caller opens an owned session.
func PreflightTextTurn(text, effort string) error {
	if !validText(text) || !validNativeID(effort) {
		return ErrProtocol
	}
	request, err := json.Marshal(map[string]any{
		"id": "coordica:18446744073709551615", "method": textTurnMethod,
		"params": textTurnParams(strings.Repeat("<", maxNativeIDBytes), text, effort),
	})
	if err != nil {
		return err
	}
	if len(request) > maxFrameBytes {
		return ErrBackpressure
	}
	return nil
}

func textTurnParams(threadID, text, effort string) map[string]any {
	return map[string]any{"threadId": threadID, "input": textInput(text), "effort": effort}
}

// StartText is the first explicit text-only operation. Native tool/reasoning
// execution remains in Codex. Other input types require a separate typed slice;
// callers cannot smuggle config or tool definitions through this message.
func (t Thread) StartText(ctx context.Context, text, effort string) (Turn, error) {
	return t.startText(ctx, text, effort, "")
}

// StartPlanQuestion selects the native experimental Plan mode for an explicitly
// configured question experiment. It supplies no tool or permission overrides.
func (t Thread) StartPlanQuestion(ctx context.Context, text, effort, model string) (Turn, error) {
	if !t.valid() || !validNativeID(model) {
		return Turn{}, ErrInvalidTarget
	}
	if !t.peer.experimental || t.commandReview {
		return Turn{}, ErrUnsupported
	}
	return t.startText(ctx, text, effort, model)
}

func (t Thread) startText(ctx context.Context, text, effort, planModel string) (Turn, error) {
	if !t.valid() {
		return Turn{}, ErrInvalidTarget
	}
	if !validText(text) || !validNativeID(effort) {
		return Turn{}, ErrProtocol
	}
	var raw json.RawMessage
	params := textTurnParams(t.id, text, effort)
	if t.commandReview {
		if err := t.peer.beginCommandReviewTurn(t.id); err != nil {
			return Turn{}, err
		}
		params["approvalPolicy"] = "untrusted"
		params["approvalsReviewer"] = "user"
		params["cwd"] = t.peer.directory
		params["sandboxPolicy"] = map[string]any{"type": "readOnly", "networkAccess": false}
	}
	if planModel != "" {
		params["collaborationMode"] = map[string]any{"mode": "plan", "settings": map[string]any{
			"model": planModel, "reasoning_effort": effort, "developer_instructions": nil,
		}}
	}
	err := t.peer.call(ctx, textTurnMethod, params, &raw)
	if err != nil {
		if t.commandReview {
			t.peer.closeCommandReview()
		}
		return Turn{}, err
	}
	turn := exactResultObject(exactResultObject(raw, "turn")["turn"], "id", "status", "items")
	var id, status string
	var items []json.RawMessage
	if json.Unmarshal(turn["id"], &id) != nil || json.Unmarshal(turn["status"], &status) != nil ||
		json.Unmarshal(turn["items"], &items) != nil || items == nil || !validNativeID(id) || !validTurnStatus(status) {
		return Turn{}, t.peer.invalidResult()
	}
	if t.commandReview {
		t.peer.bindCommandReviewTurn(id, status)
	}
	return Turn{thread: t, id: id, status: status}, nil
}

// SteerText targets this exact native Turn. A native stale-target rejection is
// returned unchanged; it never becomes a queued message or a new Turn.
func (t Turn) SteerText(ctx context.Context, text string) error {
	if !t.valid() {
		return ErrInvalidTarget
	}
	if t.thread.commandReview {
		return ErrUnsupported
	}
	if !validText(text) {
		return ErrProtocol
	}
	var result struct {
		TurnID string `json:"turnId"`
	}
	err := t.thread.peer.Call(ctx, "turn/steer", map[string]any{
		"threadId": t.thread.id, "expectedTurnId": t.id, "input": textInput(text)}, &result)
	if err == nil && result.TurnID != t.id {
		return t.thread.peer.invalidResult()
	}
	return err
}

// Interrupt acknowledges only the native RPC. Turn completion and background
// work/process stop evidence arrive separately; this does not release a Session.
func (t Turn) Interrupt(ctx context.Context) error {
	if !t.valid() {
		return ErrInvalidTarget
	}
	if t.thread.commandReview {
		t.thread.peer.closeCommandReview()
	}
	var result map[string]json.RawMessage
	err := t.thread.peer.call(ctx, "turn/interrupt", map[string]string{"threadId": t.thread.id, "turnId": t.id}, &result)
	if err == nil && result == nil {
		return t.thread.peer.invalidResult()
	}
	return err
}

func (t Turn) valid() bool { return t.thread.valid() && validNativeID(t.id) }

func validText(text string) bool {
	return text != "" && len(text) <= maxFrameBytes/2 && utf8.ValidString(text)
}

func textInput(text string) []map[string]string {
	return []map[string]string{{"type": "text", "text": text}}
}

func validTurnStatus(status string) bool {
	return status == "inProgress" || status == "completed" || status == "interrupted" || status == "failed"
}
