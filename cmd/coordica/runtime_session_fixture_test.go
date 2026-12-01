package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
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
)

type runtimeSessionFixtureRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// The fixture only accepts the native session handshake and one thread start.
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
	journal, err := os.Create(runtimeSessionJournalFile)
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
	for _, method := range expected {
		var request runtimeSessionFixtureRequest
		if !scanner.Scan() || json.Unmarshal(scanner.Bytes(), &request) != nil || request.Method != method {
			return 4
		}
		if _, err := journal.WriteString(request.Method + "\n"); err != nil {
			return 3
		}
		if !runtimeSessionFixtureReply(emit, request, scenario) {
			return 5
		}
	}
	if scanner.Scan() {
		_, _ = journal.WriteString("unexpected request\n")
		return 6
	}
	return 0
}

func runtimeSessionFixtureReply(emit *json.Encoder, request runtimeSessionFixtureRequest, scenario string) bool {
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
	default:
		return false
	}
}
