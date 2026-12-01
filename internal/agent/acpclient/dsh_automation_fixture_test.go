package acpclient

import (
	"encoding/json"
	"os"
)

const (
	dshFixtureSession = "c8d69831-89aa-46ae-9865-e916fd3e7908"
	dshFixtureAlpha   = `["offline","alpha"]`
	dshFixtureBeta    = `["offline","beta"]`
)

// This hand-written child models selected wire shapes from dsh 0.2.3-alpha.3.
// Its model routes, prompts, IDs and results are synthetic.
type dshAutomationFixture struct {
	model, effort string
	promptID      uint64
	prompt        string
}

type dshFixtureFrame struct {
	JSONRPC string `json:"jsonrpc"`
	ID      uint64 `json:"id"`
	Method  string `json:"method"`
	Params  struct {
		ProtocolVersion int
		Cwd, SessionID  string
		ConfigID        string
		Value           *string
		MCPServers      []json.RawMessage `json:"mcpServers"`
		Prompt          []struct{ Type, Text string }
	}
	Result struct {
		Outcome struct{ Outcome, OptionID string }
	}
}

func (f *dshAutomationFixture) handle(scenario string, raw []byte) bool {
	var frame dshFixtureFrame
	if json.Unmarshal(raw, &frame) != nil || frame.JSONRPC != "2.0" {
		return false
	}
	if frame.Method == "initialize" {
		return frame.ID == 1 && frame.Params.ProtocolVersion == 1 && dshFixtureReply(frame.ID, json.RawMessage(`{
			"protocolVersion":1,"agentInfo":{"name":"deepseek-harness-acp","version":"0.0.1"},"authMethods":[],
			"agentCapabilities":{"mcpCapabilities":{"http":true},"promptCapabilities":{"image":false,"audio":false,"embeddedContext":false},
			"sessionCapabilities":{"close":{},"list":{},"resume":{}}}}`))
	}
	if frame.Method == "session/new" {
		cwd, err := os.Getwd()
		if err != nil || frame.ID != 2 || frame.Params.Cwd != cwd || frame.Params.MCPServers == nil || len(frame.Params.MCPServers) != 0 {
			return false
		}
		f.model = dshFixtureAlpha
		return dshFixtureReply(frame.ID, map[string]any{"sessionId": dshFixtureSession, "configOptions": f.options()})
	}
	if frame.Method == "" {
		return f.answer(frame)
	}
	if frame.Params.SessionID != dshFixtureSession {
		return false
	}
	switch frame.Method {
	case "session/set_config_option":
		return f.selectOption(frame)
	case "session/prompt":
		return f.beginPrompt(scenario, frame)
	case "session/cancel":
		return frame.ID == 0 && f.prompt == "held" && f.endPrompt("cancelled")
	default:
		return false
	}
}

func (f *dshAutomationFixture) options() []map[string]any {
	return []map[string]any{
		{"id": "model", "name": "Model", "type": "select", "category": "model", "currentValue": f.model,
			"options": []map[string]any{{"group": "offline", "name": "Offline", "options": []map[string]string{
				{"value": dshFixtureAlpha, "name": "Alpha"}, {"value": dshFixtureBeta, "name": "Beta"},
			}}}},
		{"id": "reasoning_effort", "name": "Reasoning effort", "type": "select", "category": "thought_level", "currentValue": f.effort,
			"options": []map[string]string{{"value": "", "name": "Provider default"}, {"value": "high", "name": "High"}}},
	}
}

func (f *dshAutomationFixture) selectOption(frame dshFixtureFrame) bool {
	if frame.Params.Value == nil {
		return false
	}
	value := *frame.Params.Value
	switch frame.Params.ConfigID {
	case "model":
		if value != dshFixtureBeta {
			return false
		}
		f.model = value
	case "reasoning_effort":
		if value != "high" && value != "" {
			return false
		}
		f.effort = value
	default:
		return false
	}
	return dshFixtureReply(frame.ID, map[string]any{"configOptions": f.options()})
}

func (f *dshAutomationFixture) beginPrompt(scenario string, frame dshFixtureFrame) bool {
	if f.promptID != 0 || frame.ID < 3 || len(frame.Params.Prompt) != 1 || frame.Params.Prompt[0].Type != "text" {
		return false
	}
	f.promptID, f.prompt = frame.ID, frame.Params.Prompt[0].Text
	if scenario == "dsh-automation-usage" || scenario == "dsh-automation-malformed-usage" {
		if f.prompt != "usage" {
			return false
		}
		f.chunk("agent_thought_chunk", "fixture thought")
		if scenario == "dsh-automation-malformed-usage" {
			printUpdateFixture(dshFixtureSession, map[string]any{"sessionUpdate": "usage_update", "used": "private-invalid-count", "size": 4096})
		} else {
			f.usage(16, 4096)
			waitFixtureContinue()
		}
		return f.endPrompt("end_turn")
	}
	switch f.prompt {
	case "explicit-permission-work":
		f.usage(16, 4096)
		printUpdateFixture(dshFixtureSession, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "fixture-call",
			"title": "fixture tool", "kind": "other", "status": "in_progress",
			"rawInput": map[string]string{"command": "fixture-private-input"}})
		return dshFixtureWrite(map[string]any{"jsonrpc": "2.0", "id": 41, "method": "session/request_permission", "params": map[string]any{
			"sessionId": dshFixtureSession, "toolCall": map[string]string{"toolCallId": "fixture-call"},
			"options": []map[string]string{
				{"optionId": "allow-once", "name": "Allow once", "kind": "allow_once"},
				{"optionId": "reject-once", "name": "Reject", "kind": "reject_once"},
			},
		}})
	case "held":
		f.chunk("agent_thought_chunk", "fixture thought")
		return true
	case "auth-status":
		var notification string
		switch scenario {
		case "dsh-automation-legacy-auth-status":
			notification = `{"jsonrpc":"2.0","method":"_auth/status_update","params":{"authStatus":{"kind":"none","label":"Not logged in"}}}`
		case "dsh-automation-acp-auth-status":
			notification = `{"jsonrpc":"2.0","method":"auth/status_update","params":{"state":"unauthenticated"}}`
		default:
			return false
		}
		return dshFixtureWrite(json.RawMessage(notification)) && f.endPrompt("end_turn")
	case "after-cancel":
		f.chunk("agent_message_chunk", "fixture reply")
		return f.endPrompt("end_turn")
	default:
		return false
	}
}

func (f *dshAutomationFixture) answer(frame dshFixtureFrame) bool {
	if f.prompt != "explicit-permission-work" || frame.ID != 41 || frame.Result.Outcome.Outcome != "selected" || frame.Result.Outcome.OptionID != "reject-once" {
		return false
	}
	printUpdateFixture(dshFixtureSession, map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "fixture-call", "status": "failed",
		"content": []map[string]any{{"type": "content", "content": map[string]string{"type": "text", "text": "fixture-private-tool-result"}}}})
	f.chunk("agent_message_chunk", "fixture rejection")
	return f.endPrompt("end_turn")
}

func (f *dshAutomationFixture) endPrompt(reason string) bool {
	id := f.promptID
	f.promptID, f.prompt = 0, ""
	return dshFixtureReply(id, map[string]string{"stopReason": reason})
}

func (f *dshAutomationFixture) chunk(kind, content string) {
	printUpdateFixture(dshFixtureSession, map[string]any{
		"sessionUpdate": kind, "messageId": "fixture-" + f.prompt, "content": map[string]string{"type": "text", "text": content},
	})
}

func (f *dshAutomationFixture) usage(used, size uint64) {
	printUpdateFixture(dshFixtureSession, map[string]any{"sessionUpdate": "usage_update", "used": used, "size": size})
}

func dshFixtureReply(id uint64, result any) bool {
	return dshFixtureWrite(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func dshFixtureWrite(frame any) bool { return json.NewEncoder(os.Stdout).Encode(frame) == nil }
