package acpclient

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

const claudeFixtureMarker = "offline-claude-acp"
const claudeFixtureSessionID = "claude-fixture-session"
const claudeFixtureToolID = "toolu_fixture"
const claudeFixtureFirstChunk = "第一段"
const claudeFixtureLastChunk = "Tool declined."

func claudeFixtureConfig(t *testing.T, scenario string) (Config, string) {
	t.Helper()
	config, journal := fixtureConfig(t, scenario)
	config.Args = []string{"-test.run=^TestClaudeACPFixtureProcess$", "--", claudeFixtureMarker}
	config.Env = slices.DeleteFunc(config.Env, func(entry string) bool {
		return strings.HasPrefix(entry, "COORDICA_ACP_FIXTURE=")
	})
	return config, journal
}

type claudeFixtureProcess struct {
	input   *bufio.Scanner
	journal *os.File
}

// This child emits hand-written ACP v1 frames based on bridge v0.113.0.
// It has no provider, credential, tool, or network access code.
func TestClaudeACPFixtureProcess(t *testing.T) {
	if os.Args[len(os.Args)-1] != claudeFixtureMarker {
		return
	}
	journal, err := os.OpenFile(os.Getenv("COORDICA_ACP_JOURNAL"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		claudeFixtureFail("open journal")
	}
	f := claudeFixtureProcess{input: bufio.NewScanner(os.Stdin), journal: journal}
	f.input.Buffer(make([]byte, 1024), maxFrameBytes)
	scenario := os.Getenv("COORDICA_ACP_SCENARIO")
	f.expectInitialize()
	if scenario == "auth-status-before-initialize" {
		f.authStatusNotices()
	} else {
		f.initialize()
		f.afterInitialize(scenario)
	}
	if f.input.Scan() {
		f.record()
		claudeFixtureFail("unexpected trailing request")
	}
	_ = journal.Close()
	os.Exit(0)
}

func (f claudeFixtureProcess) afterInitialize(scenario string) {
	if scenario == "supported-session-frames" {
		f.authStatusNotices()
	}
	f.expectNewSession()
	switch scenario {
	case "legacy-auth-status":
		f.send(`{"jsonrpc":"2.0","method":"_auth/status_update","params":{"authStatus":{"kind":"none","label":"Not logged in"}}}`)
	case "acp-auth-status":
		f.send(`{"jsonrpc":"2.0","method":"auth/status_update","params":{"state":"unauthenticated"}}`)
	case "usage-update":
		f.configureSession()
		f.expectPrompt("4")
		f.textChunk(claudeFixtureFirstChunk)
		f.update(`{"sessionUpdate":"usage_update","used":7,"size":100000}`)
		waitFixtureContinue()
		f.send(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)
	case "malformed-usage-update":
		f.configureSession()
		f.expectPrompt("4")
		f.textChunk(claudeFixtureFirstChunk)
		f.update(`{"sessionUpdate":"usage_update","used":7.5,"size":100000}`)
		f.send(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)
	case "supported-session-frames":
		f.authStatusNotices()
		f.configureSession()
		f.runTurns()
	default:
		f.authStatusScenario(scenario)
	}
}

func (f claudeFixtureProcess) expectInitialize() {
	var request struct {
		ProtocolVersion    int
		ClientCapabilities struct {
			Terminal bool
			FS       struct{ ReadTextFile, WriteTextFile bool }
			Auth     json.RawMessage
		}
	}
	f.expect("1", "initialize", &request)
	capabilities := request.ClientCapabilities
	if request.ProtocolVersion != 1 || capabilities.Terminal ||
		capabilities.FS.ReadTextFile || capabilities.FS.WriteTextFile || capabilities.Auth != nil {
		claudeFixtureFail("unexpected initialize capabilities")
	}
}

func (f claudeFixtureProcess) initialize() {
	f.send(`{"jsonrpc":"2.0","id":1,"result":{
		"protocolVersion":1,
		"agentInfo":{"name":"@agentclientprotocol/claude-agent-acp","title":"Claude Agent","version":"0.113.0"},
		"agentCapabilities":{"loadSession":true,"promptCapabilities":{"image":true,"embeddedContext":true},
			"mcpCapabilities":{"http":true,"sse":true,"acp":true},"sessionCapabilities":{"close":{},"resume":{}},
			"auth":{"status":{},"logout":{}},"_meta":{"authStatus":{}}},
		"authMethods":[]}}`)
}

func (f claudeFixtureProcess) expectNewSession() {
	var request struct {
		Cwd        string
		MCPServers []json.RawMessage
	}
	f.expect("2", "session/new", &request)
	cwd, err := os.Getwd()
	if err != nil || request.Cwd != cwd || request.MCPServers == nil || len(request.MCPServers) != 0 {
		claudeFixtureFail("unexpected session directory or MCP registrations")
	}
}

func claudeFixtureModeOptions(current string) string {
	return fmt.Sprintf(`[{"id":"mode","name":"Mode","category":"mode","type":"select","currentValue":%q,
		"options":[{"value":"default","name":"Manual"},{"value":"acceptEdits","name":"Accept edits"},
			{"value":"plan","name":"Plan"},{"value":"auto","name":"Auto"}]}]`, current)
}

func (f claudeFixtureProcess) configureSession() {
	f.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":%q,"configOptions":%s}}`,
		claudeFixtureSessionID, claudeFixtureModeOptions("auto")))
	f.update(`{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"help","description":"Fixture command"}]}`)

	var option struct{ SessionID, ConfigID, Value string }
	f.expect("3", "session/set_config_option", &option)
	if option.SessionID != claudeFixtureSessionID || option.ConfigID != "mode" || option.Value != "default" {
		claudeFixtureFail("prompt requires explicit default mode selection")
	}
	f.update(`{"sessionUpdate":"current_mode_update","currentModeId":"default"}`)
	f.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"result":{"configOptions":%s}}`, claudeFixtureModeOptions("default")))
}

func (f claudeFixtureProcess) runTurns() {
	f.expectPrompt("4")
	f.textChunk(claudeFixtureFirstChunk)
	f.update(fmt.Sprintf(`{"sessionUpdate":"tool_call","toolCallId":%q,"title":"Open fixture","kind":"read","status":"pending"}`,
		claudeFixtureToolID))
	f.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":101,"method":"session/request_permission","params":{
		"sessionId":%q,"toolCall":{"toolCallId":%q,"title":"Open fixture","kind":"read"},
		"options":[{"optionId":"allow-once","name":"Yes","kind":"allow_once"},{"optionId":"reject","name":"No","kind":"reject_once"}]}}`,
		claudeFixtureSessionID, claudeFixtureToolID))
	f.authStatusNotices()
	f.update(syntheticSessionInfo)
	f.textChunk("Awaiting decision.")
	var reply struct {
		Outcome struct{ Outcome, OptionID string }
	}
	f.expect("101", "", &reply)
	if reply.Outcome.Outcome != "selected" || reply.Outcome.OptionID != "reject" {
		claudeFixtureFail("choice was not the explicit native rejection")
	}
	f.textChunk(claudeFixtureLastChunk)
	f.send(`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`)

	f.expectPrompt("5")
	f.update(syntheticSessionInfo)
	f.textChunk("Same session.")
	f.send(`{"jsonrpc":"2.0","id":5,"result":{"stopReason":"end_turn"}}`)
}

func (f claudeFixtureProcess) expectPrompt(id string) {
	var prompt struct {
		SessionID string
		Prompt    []struct{ Type, Text string }
	}
	f.expect(id, "session/prompt", &prompt)
	if prompt.SessionID != claudeFixtureSessionID || len(prompt.Prompt) != 1 ||
		prompt.Prompt[0].Type != "text" || prompt.Prompt[0].Text == "" {
		claudeFixtureFail("invalid prompt identity or content")
	}
}

func (f claudeFixtureProcess) expect(id, method string, payload any) {
	if !f.input.Scan() {
		claudeFixtureFail("missing " + method + " frame")
	}
	f.record()
	var message struct {
		JSONRPC, Method    string
		ID, Params, Result json.RawMessage
	}
	if json.Unmarshal(f.input.Bytes(), &message) != nil ||
		message.JSONRPC != "2.0" || string(message.ID) != id || message.Method != method {
		claudeFixtureFail("unexpected frame for " + method)
	}
	raw := message.Params
	if method == "" {
		raw = message.Result
	}
	if json.Unmarshal(raw, payload) != nil {
		claudeFixtureFail("invalid payload for " + method)
	}
}

func (f claudeFixtureProcess) record() {
	if _, err := fmt.Fprintln(f.journal, f.input.Text()); err != nil {
		claudeFixtureFail("record input")
	}
}

func (f claudeFixtureProcess) update(body string) {
	f.send(fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":%s}}`,
		claudeFixtureSessionID, body))
}

func (f claudeFixtureProcess) textChunk(text string) {
	f.update(fmt.Sprintf(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":%q}}`, text))
}

func (f claudeFixtureProcess) send(frame string) {
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(frame)); err != nil {
		claudeFixtureFail("encode reply")
	}
	compact.WriteByte('\n')
	if _, err := os.Stdout.Write(compact.Bytes()); err != nil {
		claudeFixtureFail("send reply")
	}
}

func claudeFixtureFail(reason string) {
	fmt.Fprintln(os.Stderr, "Claude ACP fixture:", reason)
	os.Exit(7)
}
