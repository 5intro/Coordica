package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	runtimeSessionCLIEnv       = "COORDICA_RUNTIME_SESSION_CLI_FIXTURE"
	runtimeSessionScenarioFile = ".coordica-runtime-session-fixture"
	runtimeSessionJournalFile  = ".coordica-runtime-session-journal"
	runtimeSessionModel        = "fixture-model"
	runtimeSessionNativeID     = "fixture-native-thread"
	runtimeSessionForeignID    = "fixture-foreign-thread"
	runtimeSessionPrivate      = "fixture-private-native-content"
	runtimeSessionParentSecret = "fixture-parent-credential"
	runtimeSessionFirstInput   = "fixture first request"
	runtimeSessionSecondInput  = "fixture second request"
	runtimeSessionFirstAnswer  = "fixture first answer"
	runtimeSessionSecondAnswer = "fixture second answer"
	runtimeSessionTurnEffort   = "medium"
)

type runtimeSessionFixtureRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func runtimeSessionFixtureTurnCount(scenario string) int {
	switch scenario {
	case "two-turns", "second-failed", "disconnect-second":
		return 2
	case "delta-only", "conflicting-before-ack", "disconnect-first":
		return 1
	default:
		return 0
	}
}

// The fixture accepts the handshake, one thread and the scenario's explicit turns.
func runtimeSessionFixturePeer(scenario string) int {
	home := os.Getenv("CODEX_HOME")
	if !filepath.IsAbs(home) || !strings.HasPrefix(filepath.Base(home), "native-") {
		return 2
	}
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "TMPDIR"} {
		if os.Getenv(key) != home {
			return 2
		}
	}
	for _, key := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", runtimeSessionCLIEnv} {
		if _, exists := os.LookupEnv(key); exists {
			return 2
		}
	}
	journal, err := os.OpenFile(runtimeSessionJournalFile, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return 3
	}
	defer journal.Close()
	scanner := bufio.NewScanner(os.Stdin)
	emit := json.NewEncoder(os.Stdout)
	expected := []string{"initialize"}
	if scenario != "bad-initialize" {
		expected = append(expected, "initialized", "thread/start")
	}
	for range runtimeSessionFixtureTurnCount(scenario) {
		expected = append(expected, "turn/start")
	}
	ordinal := 0
	for _, method := range expected {
		var request runtimeSessionFixtureRequest
		if !scanner.Scan() || json.Unmarshal(scanner.Bytes(), &request) != nil || request.Method != method {
			return 4
		}
		if _, err := journal.WriteString(request.Method + "\n"); err != nil {
			return 3
		}
		if method == "turn/start" {
			ordinal++
		}
		if !runtimeSessionFixtureReply(emit, request, scenario, ordinal) {
			return 5
		}
	}
	if scenario == "disconnect-first" || scenario == "disconnect-second" {
		return 0
	}
	if scanner.Scan() {
		_, _ = journal.WriteString("unexpected request\n")
		return 6
	}
	return 0
}

func runtimeSessionFixtureReply(emit *json.Encoder, request runtimeSessionFixtureRequest, scenario string, ordinal int) bool {
	if request.Method == "initialized" {
		return len(request.ID) == 0
	}
	var id string
	if json.Unmarshal(request.ID, &id) != nil || id == "" {
		return false
	}
	respond := func(result any) bool {
		return emit.Encode(map[string]any{"id": request.ID, "result": result}) == nil
	}
	if request.Method == "initialize" {
		var params struct {
			Capabilities struct {
				ExperimentalAPI bool `json:"experimentalApi"`
			} `json:"capabilities"`
		}
		if json.Unmarshal(request.Params, &params) != nil || !params.Capabilities.ExperimentalAPI {
			return false
		}
		if scenario == "bad-initialize" {
			return respond(map[string]string{"codexHome": runtimeSessionPrivate})
		}
		return respond(map[string]string{"userAgent": "runtime-session-fixture", "codexHome": os.Getenv("CODEX_HOME"),
			"platformFamily": "fixture", "platformOs": "fixture"})
	}
	if request.Method == "turn/start" {
		return runtimeSessionFixtureTurn(emit, request.Params, respond, scenario, ordinal)
	}
	var params struct {
		Directory string `json:"cwd"`
		Model     string `json:"model"`
		Approval  string `json:"approvalPolicy"`
		Sandbox   string `json:"sandbox"`
		Fallback  *bool  `json:"allowProviderModelFallback"`
	}
	cwd, err := os.Getwd()
	if err != nil || json.Unmarshal(request.Params, &params) != nil || params.Directory != cwd ||
		params.Model != runtimeSessionModel || params.Approval != "never" || params.Sandbox != "read-only" ||
		params.Fallback == nil || *params.Fallback {
		return false
	}
	started := func(id string) bool {
		thread := map[string]string{"id": id, "name": runtimeSessionPrivate}
		return emit.Encode(map[string]any{"method": "thread/started", "params": map[string]any{"thread": thread}}) == nil
	}
	result := map[string]any{"thread": map[string]string{"id": runtimeSessionNativeID}, "model": params.Model,
		"modelProvider": "fixture-provider", "cwd": params.Directory, "approvalPolicy": params.Approval,
		"sandbox": map[string]string{"type": "readOnly"}}
	switch scenario {
	case "matching-before-response":
		return started(runtimeSessionForeignID) && started(runtimeSessionNativeID) && respond(result)
	case "matching-after-response":
		return respond(result) && started(runtimeSessionForeignID) && started(runtimeSessionNativeID)
	case "foreign-only":
		return started(runtimeSessionForeignID) && respond(result)
	case "two-turns", "second-failed", "delta-only", "conflicting-before-ack", "disconnect-first", "disconnect-second":
		return respond(result) && started(runtimeSessionNativeID)
	default:
		return false
	}
}

func runtimeSessionFixtureTurnID(ordinal int) string {
	return "fixture-native-turn-" + strconv.Itoa(ordinal)
}

func runtimeSessionFixtureTurn(emit *json.Encoder, raw json.RawMessage, respond func(any) bool, scenario string, ordinal int) bool {
	var params struct {
		ThreadID string `json:"threadId"`
		Effort   string `json:"effort"`
		Input    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"input"`
	}
	prompt, answer := runtimeSessionFirstInput, runtimeSessionFirstAnswer
	if ordinal == 2 {
		prompt, answer = runtimeSessionSecondInput, runtimeSessionSecondAnswer
	}
	if json.Unmarshal(raw, &params) != nil || params.ThreadID != runtimeSessionNativeID || params.Effort != runtimeSessionTurnEffort ||
		len(params.Input) != 1 || params.Input[0].Type != "text" || params.Input[0].Text != prompt {
		return false
	}
	turnID := runtimeSessionFixtureTurnID(ordinal)
	ack := func() bool {
		return respond(map[string]any{"turn": map[string]any{"id": turnID, "status": "inProgress", "items": []any{}}})
	}
	notify := func(method string, params map[string]any) bool {
		return emit.Encode(map[string]any{"method": method, "params": params}) == nil
	}
	complete := func(threadID, turnID, status string) bool {
		turn := map[string]any{"id": turnID, "status": status, "items": []any{}, "error": nil}
		if status == "failed" {
			turn["error"] = map[string]string{"message": runtimeSessionPrivate}
		}
		return notify("turn/completed", map[string]any{"threadId": threadID, "turn": turn})
	}
	item := func(threadID, turnID, phase, text string) bool {
		message := map[string]string{"id": "reused-item-id", "type": "agentMessage", "phase": phase, "text": text}
		return notify("item/completed", map[string]any{"threadId": threadID, "turnId": turnID, "item": message})
	}
	if !notify("turn/started", map[string]any{"threadId": runtimeSessionNativeID, "turn": map[string]string{"id": turnID}}) ||
		!notify("item/agentMessage/delta", map[string]any{"threadId": runtimeSessionNativeID, "turnId": turnID,
			"itemId": "reused-item-id", "delta": runtimeSessionPrivate}) {
		return false
	}
	if ordinal == 1 && scenario == "disconnect-first" || ordinal == 2 && scenario == "disconnect-second" {
		// Send a matching final item but omit the terminal notification before EOF.
		return ack() && item(runtimeSessionNativeID, turnID, "final_answer", runtimeSessionPrivate)
	}
	if ordinal == 1 {
		if scenario == "delta-only" {
			return ack() && item(runtimeSessionNativeID, turnID, "commentary", runtimeSessionPrivate) &&
				complete(runtimeSessionNativeID, turnID, "completed")
		}
		if scenario == "conflicting-before-ack" {
			return item(runtimeSessionNativeID, turnID, "final_answer", runtimeSessionPrivate) &&
				complete(runtimeSessionNativeID, turnID, "completed") &&
				complete(runtimeSessionNativeID, turnID, "failed") && ack()
		}
		// A complete response and terminal can both be read before turn/start settles.
		return item(runtimeSessionNativeID, turnID, "final_answer", answer) &&
			complete(runtimeSessionNativeID, turnID, "completed") && ack()
	}
	oldTurn := runtimeSessionFixtureTurnID(1)
	if !ack() || !item(runtimeSessionNativeID, oldTurn, "final_answer", runtimeSessionPrivate) ||
		!complete(runtimeSessionNativeID, oldTurn, "completed") ||
		!item(runtimeSessionForeignID, turnID, "final_answer", runtimeSessionPrivate) ||
		!complete(runtimeSessionForeignID, turnID, "failed") {
		return false
	}
	if scenario == "second-failed" {
		return item(runtimeSessionNativeID, turnID, "final_answer", runtimeSessionPrivate) &&
			complete(runtimeSessionNativeID, turnID, "failed")
	}
	return item(runtimeSessionNativeID, turnID, "final_answer", answer) &&
		complete(runtimeSessionNativeID, turnID, "completed")
}
