package acpclient

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
)

const dshResumeFixturePrefix = "dsh-automation-resume-"

type dshSavedFixtureSession struct {
	ID  string `json:"sessionId"`
	Cwd string `json:"cwd"`
}

// This synthetic disk record carries only a fixture ID and cwd. It does not
// implement or read dsh persistence or model context.
func handleDshResumeFixture(scenario string, raw []byte) bool {
	var frame dshFixtureFrame
	if json.Unmarshal(raw, &frame) != nil || frame.JSONRPC != "2.0" {
		return false
	}
	fixture := dshAutomationFixture{model: dshFixtureAlpha}
	if frame.Method == "initialize" {
		caps := map[string]any{"close": map[string]any{}, "list": map[string]any{}}
		switch scenario {
		case "missing-capability":
		case "null-capability":
			caps["resume"] = nil
		case "bad-capability":
			caps["resume"] = true
		default:
			return fixture.handle(dshResumeFixturePrefix+scenario, raw)
		}
		return frame.ID == 1 && frame.Params.ProtocolVersion == 1 && dshFixtureReply(frame.ID, map[string]any{
			"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": true, "sessionCapabilities": caps},
		})
	}

	root := os.Getenv("COORDICA_ACP_RESUME_STORE")
	cwd, err := os.Getwd()
	if !filepath.IsAbs(root) || err != nil {
		return false
	}
	diskPath := filepath.Join(root, "session.json")
	if frame.Method == "session/prompt" && scenario == "resume" {
		return fixtureSessionMatches(diskPath, frame.Params.SessionID, cwd) && frame.ID >= 3 &&
			len(frame.Params.Prompt) == 1 && frame.Params.Prompt[0].Type == "text" && frame.Params.Prompt[0].Text == "explicit next prompt" &&
			dshFixtureReply(frame.ID, map[string]string{"stopReason": "end_turn"})
	}
	if frame.ID != 2 || frame.Params.Cwd != cwd || frame.Params.MCPServers == nil || len(frame.Params.MCPServers) != 0 {
		return false
	}
	if frame.Method == "session/new" && scenario == "create" && frame.Params.SessionID == "" {
		saved := dshSavedFixtureSession{ID: rand.Text(), Cwd: cwd}
		data, _ := json.Marshal(saved)
		return os.WriteFile(diskPath, data, 0600) == nil && dshFixtureReply(frame.ID, map[string]string{"sessionId": saved.ID})
	}
	if frame.Method != "session/resume" || frame.Params.SessionID == "" {
		return false
	}
	return dshResumeFixtureReply(scenario, diskPath, frame, fixture)
}

func fixtureSessionMatches(path, id, cwd string) bool {
	var saved dshSavedFixtureSession
	data, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(data, &saved) == nil && saved.ID == id && saved.Cwd == cwd
}

func dshResumeFixtureReply(scenario, path string, frame dshFixtureFrame, fixture dshAutomationFixture) bool {
	switch scenario {
	case "resume", "rejected":
		if scenario == "resume" && fixtureSessionMatches(path, frame.Params.SessionID, frame.Params.Cwd) {
			return dshFixtureReply(frame.ID, map[string]any{"configOptions": fixture.options()})
		}
		return dshFixtureWrite(map[string]any{"jsonrpc": "2.0", "id": frame.ID,
			"error": map[string]any{"code": -32602, "message": "private-unknown-session"}})
	case "echo":
		return dshFixtureReply(frame.ID, map[string]any{"sessionId": frame.Params.SessionID})
	case "disconnect":
		os.Exit(0)
	case "hold":
		waitFixtureContinue()
		return dshFixtureReply(frame.ID, map[string]any{})
	case "wrong-id":
		return dshFixtureReply(frame.ID+1, map[string]any{})
	case "mismatched-id":
		return dshFixtureReply(frame.ID, map[string]any{"sessionId": "different-native-id"})
	case "null-id":
		return dshFixtureReply(frame.ID, map[string]any{"sessionId": nil})
	case "bad-options":
		return dshFixtureReply(frame.ID, map[string]any{"configOptions": "private-invalid-options"})
	case "null-result":
		return dshFixtureReply(frame.ID, nil)
	}
	return false
}
