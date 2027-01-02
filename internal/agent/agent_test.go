package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"coordica/internal/process"
)

func TestMain(m *testing.M) {
	// Windows Desktop and npm launchers route through bundled executable
	// dispatchers. In synthetic tests the executable is this test binary.
	if len(os.Args) > 3 && os.Args[1] == "--expose-internals" && strings.HasSuffix(strings.ToLower(os.Args[2]), `app.asar\dsh\node_modules\@deepseek-ai\dsh-desktop-host\lib\cli.js`) {
		os.Args = append(os.Args[:1], os.Args[3:]...)
	} else if len(os.Args) > 2 && strings.HasSuffix(strings.ToLower(os.Args[1]), `node_modules\@deepseek-ai\dsh\bin\cli.js`) {
		os.Args = append(os.Args[:1], os.Args[2:]...)
	}
	if len(os.Args) > 1 {
		if os.Args[1] == "--slow-version" {
			time.Sleep(time.Minute)
			os.Exit(0)
		}
		if os.Args[1] == "-p" && strings.Contains(strings.Join(os.Args, " "), "--input-format stream-json") {
			fakeClaudeCatalog()
			os.Exit(0)
		}
		if os.Getenv("AGENT_TEST_MODEL_PROTOCOL") == "acp" && (os.Args[1] == "--profile" || os.Args[1] == "acp") {
			fakeConfiguredACP()
			os.Exit(0)
		}
		if os.Args[1] == "app-server" {
			fakeModelCatalog()
			os.Exit(0)
		}
		if os.Args[1] == "--version" {
			if os.Getenv("AGENT_TEST_DSH_EMPTY_VERSION") == "1" {
				os.Exit(0)
			}
			version := os.Getenv("AGENT_TEST_VERSION")
			if version == "" {
				version = "fixture 1.1.0"
			}
			fmt.Println(version)
			os.Exit(0)
		}
		if os.Args[1] == "--config" && slices.Contains(os.Args, "sandbox") {
			fakeWindowsSandboxProbe()
			os.Exit(0)
		}

		if os.Args[1] == "--ask-for-approval" {
			prompt, _ := io.ReadAll(os.Stdin)
			fakeCodex(string(prompt))
			os.Exit(0)
		}
		if os.Args[1] == "-p" {
			prompt, _ := io.ReadAll(os.Stdin)
			fakeClaude(string(prompt))
			os.Exit(0)
		}
		if os.Args[1] == "--mode" {
			fakePi()
			os.Exit(0)
		}
		if os.Args[1] == "--profile" || os.Args[1] == "acp" {
			fakeACP()
			os.Exit(0)
		}
	}
	if os.Getenv("COORDICA_AGENT_FIXTURE") == "1" || len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-test.") {
		os.Exit(2)
	}
	// Fixture subprocesses have no work after their protocol teardown. Avoid
	// the race runtime's default one-second exit delay in each child; race
	// detection remains enabled, including all adapter receive/write loops.
	os.Setenv("GORACE", os.Getenv("GORACE")+" atexit_sleep_ms=0")
	os.Exit(m.Run())
}
func recordForbiddenFixtureAction(action string) {
	if action == os.Getenv("AGENT_TEST_FORBIDDEN_ACTION") {
		if path := os.Getenv("AGENT_TEST_FORBIDDEN_FILE"); path != "" {
			os.WriteFile(path, []byte(action), 0600)
		}
	}
}
func printJSON(v any) { data, _ := json.Marshal(v); fmt.Println(string(data)) }

const windowsLeaderFixturePrompt = "COORDICA_INITIALIZATION_V1\nWINDOWS_LEADER_FIXTURE_ARGS"

func fakeCodex(scenario string) {
	printJSON(map[string]any{"type": "thread.started", "thread_id": "codex-session"})
	if scenario == "cancel" {
		time.Sleep(time.Minute)
		return
	}
	if scenario == "malformed" {
		fmt.Println("terminal display is not JSON")
		return
	}
	if scenario == "incomplete" {
		return
	}
	if strings.HasPrefix(scenario, "Coordica isolated diagnostic.") {
		mode := os.Getenv("AGENT_TEST_FORMAL_PROBE")
		if mode == "helper-then-generic" {
			printJSON(map[string]any{"type": "item.completed", "item": map[string]any{"type": "command_execution", "status": "failed", "exit_code": -1, "aggregated_output": "orchestrator_helper_exit_nonzero: setup helper exited with status Some(1)"}})
			printJSON(map[string]any{"type": "item.completed", "item": map[string]any{"type": "command_execution", "status": "failed", "exit_code": -1, "aggregated_output": "ordinary command interruption"}})
			printJSON(map[string]any{"type": "turn.completed"})
			return
		}
		_, rest, ok := strings.Cut(scenario, `cmd.exe /d /c "`)
		path, _, found := strings.Cut(rest, `"`)
		if !ok || !found || filepath.IsAbs(path) || filepath.Base(path) != windowsProbeScriptName {
			return
		}
		dir := filepath.Dir(path)
		marker, err := os.ReadFile(filepath.Join(dir, "input.txt"))
		if err != nil {
			return
		}
		output := string(marker)
		if slices.Contains(os.Args, "read-only") {
			output += "COORDICA_CREATE_DENIED\r\nCOORDICA_OVERWRITE_DENIED\r\n"
		} else {
			if mode != "no-write" {
				if os.WriteFile(filepath.Join(dir, "output.txt"), marker, 0600) != nil || os.WriteFile(filepath.Join(dir, "existing.txt"), marker, 0600) != nil {
					return
				}
			}
			output += "COORDICA_CREATE_OK\r\nCOORDICA_OVERWRITE_OK\r\n"
		}
		if mode == "no-command" {
			printJSON(map[string]any{"type": "item.completed", "item": map[string]any{"type": "agent_message", "text": output}})
		} else {
			printJSON(map[string]any{"type": "item.completed", "item": map[string]any{"type": "command_execution", "status": "completed", "exit_code": 0, "command": path, "aggregated_output": output}})
		}
		printJSON(map[string]any{"type": "turn.completed"})
		return
	}
	diagnostic := "approval request failed: fixture private detail http://only-test-proxy.invalid:3012"
	switch scenario {
	case "formal-helper-canceled", "formal-helper-init", "formal-helper-recovered", "ordinary-negative", "formal-helper-then-generic", "formal-helper-timeout", "formal-positive":
		output := "orchestrator_helper_launch_canceled: 1223"
		switch scenario {
		case "formal-helper-init":
			output = "orchestrator_helper_exit_nonzero: setup helper exited with status Some(1)"
		case "ordinary-negative":
			output = "ordinary command interruption"
		case "formal-helper-timeout":
			output = "orchestrator_helper_timeout: setup helper timed out"
		case "formal-positive":
			output = "ordinary assertion failed"
		}
		exitCode := -1
		if scenario == "formal-positive" {
			exitCode = 1
		}
		printJSON(map[string]any{"type": "item.completed", "item": map[string]any{"id": "cmd1", "type": "command_execution", "status": "failed", "exit_code": exitCode, "aggregated_output": output}})
		if scenario == "formal-helper-then-generic" {
			printJSON(map[string]any{"type": "item.completed", "item": map[string]any{"id": "cmd2", "type": "command_execution", "status": "failed", "exit_code": -1, "aggregated_output": "ordinary command interruption"}})
		}
		if scenario == "formal-helper-recovered" {
			printJSON(map[string]any{"type": "item.completed", "item": map[string]any{"id": "cmd2", "type": "command_execution", "status": "completed", "exit_code": 0, "aggregated_output": "actual successful command"}})
		}
	case "formal-policy-mismatch", "formal-policy-match":
		policy := "never"
		if scenario == "formal-policy-mismatch" {
			policy = "on-request"
		}
		printJSON(map[string]any{"type": "turn_context", "payload": map[string]any{"approval_policy": policy}})
	case "approval-denied":
		// Explicit Codex error event. Even with process and turn success
		// recorded afterwards, the actual denial is not a successful Run.
		printJSON(map[string]any{"type": "error", "message": diagnostic})
	case "approval-error-item":
		printJSON(map[string]any{"type": "item.completed", "item": map[string]any{"type": "error", "message": diagnostic}})
	case "approval-turn-failed":
		printJSON(map[string]any{"type": "turn.failed", "error": map[string]any{"message": diagnostic}})
		return
	case "approval-failed-tool", "approval-nonzero-tool", "approval-quoted-output":
		status, exitCode := "completed", 0
		if scenario == "approval-failed-tool" {
			status = "failed"
		} else if scenario == "approval-nonzero-tool" {
			exitCode = 1
		}
		printJSON(map[string]any{"type": "item.completed", "item": map[string]any{
			"type": "command_execution", "status": status, "exit_code": exitCode,
			"aggregated_output": diagnostic,
		}})
	case "workspace-network-recovered", "workspace-encoding-recovered", "workspace-network-terminal":
		message := "connection refused"
		if scenario == "workspace-encoding-recovered" {
			message = "invalid utf-8"
		}
		printJSON(map[string]any{"type": "item.completed", "item": map[string]any{
			"type": "command_execution", "status": "failed", "exit_code": 1, "aggregated_output": message,
		}})
		if scenario == "workspace-network-terminal" {
			printJSON(map[string]string{"type": "turn.failed"})
			return
		}
		printJSON(map[string]any{"type": "item.completed", "item": map[string]any{
			"type": "command_execution", "status": "completed", "exit_code": 0, "aggregated_output": "fixed",
		}})
	case "host-encoding-error":
		printJSON(map[string]any{"type": "error", "message": "invalid utf-8: fixture private detail"})
	case "host-network-process-exit":
		printJSON(map[string]any{"type": "error", "message": "connection refused: fixture private detail"})
		printJSON(map[string]any{"type": "turn.completed"})
		os.Exit(3)
	case "host-network-terminal":
		printJSON(map[string]any{"type": "turn.failed", "error": map[string]any{"message": "connection refused: fixture private detail"}})
		return
	case "approval-quoted-stderr", "approval-stderr-failed":
		fmt.Fprintln(os.Stderr, diagnostic)
		if scenario == "approval-stderr-failed" {
			printJSON(map[string]string{"type": "turn.failed"})
			return
		}
	}
	if scenario == "failed" {
		printJSON(map[string]string{"type": "turn.failed"})
		return
	}
	if scenario == "reconnect" || scenario == "diagnostic-only" {
		printJSON(map[string]any{"type": "error", "message": "Reconnecting... 2/5 (request timed out)"})
		if scenario == "diagnostic-only" {
			return
		}
	}
	text := "done"
	if scenario == "approval-quoted-prose" {
		text = diagnostic
	}
	if scenario == "schema args" {
		index := slices.Index(os.Args, "--output-schema")
		if index < 0 || index+1 == len(os.Args) {
			return
		}
		data, err := os.ReadFile(os.Args[index+1])
		if err != nil || string(data) != `{"type":"object"}` {
			return
		}
	}
	if scenario == "args" || scenario == "schema args" || scenario == windowsLeaderFixturePrompt {
		raw, _ := json.Marshal(os.Args[1:])
		text = string(raw)
	}
	printJSON(map[string]any{"type": "new.telemetry", "access_token": "fixture-secret"})
	printJSON(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": text}})
	printJSON(map[string]any{"type": "turn.completed", "usage": map[string]int{"input_tokens": 10}})
}
func fakeClaude(scenario string) {
	printJSON(map[string]any{"type": "system", "subtype": "init", "session_id": "claude-session"})
	if scenario == "cancel" {
		time.Sleep(time.Minute)
		return
	}
	if scenario == "incomplete" {
		return
	}
	if scenario == "malformed" {
		fmt.Println("plain text is not a protocol")
		return
	}
	subtype := "success"
	if scenario == "failed" {
		subtype = "error_during_execution"
	}
	text := "done"
	if scenario == "args" {
		raw, _ := json.Marshal(os.Args[1:])
		text = string(raw)
	}
	if scenario == "args" {
		for _, arg := range os.Args {
			if arg == "--json-schema" {
				printJSON(map[string]any{"type": "result", "subtype": "success", "result": "non-authoritative prose", "structured_output": map[string]any{"argv": os.Args[1:]}, "session_id": "claude-session"})
				return
			}
		}
	}
	if strings.HasPrefix(scenario, "structured-") {
		envelope := map[string]any{"type": "result", "subtype": "success", "result": "Prose contains {\"answer\":\"wrong\"}", "session_id": "claude-session"}
		switch scenario {
		case "structured-ok":
			envelope["structured_output"] = map[string]string{"answer": "right"}
		case "structured-null":
			envelope["structured_output"] = nil
		case "structured-string":
			envelope["structured_output"] = `{"answer":"wrong"}`
		case "structured-array":
			envelope["structured_output"] = []string{"wrong"}
		case "structured-failed":
			envelope["is_error"] = true
			envelope["subtype"] = "error_max_structured_output_retries"
			envelope["structured_output"] = map[string]string{"answer": "wrong"}
		}
		printJSON(envelope)
		return
	}
	printJSON(map[string]any{"type": "result", "subtype": subtype, "is_error": scenario == "failed", "result": text, "session_id": "claude-session"})
}
func fakeACP() {
	scanner := bufio.NewScanner(os.Stdin)
	scenario := ""
	sessionID := "dsh-session"
	var promptID json.RawMessage
	for scanner.Scan() {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(scanner.Bytes(), &msg) != nil {
			os.Exit(4)
		}
		respond := func(result any) { printJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result}) }
		switch msg.Method {
		case "initialize":
			capabilities := map[string]any{"loadSession": true, "sessionCapabilities": map[string]any{"resume": map[string]any{}, "close": map[string]any{}}}
			if os.Getenv("AGENT_TEST_ACP_CAPS") == "no-resume" {
				capabilities["loadSession"] = false
				capabilities["sessionCapabilities"] = map[string]any{}
			}
			if os.Getenv("AGENT_TEST_ACP_CAPS") == "no-close" {
				capabilities["sessionCapabilities"] = map[string]any{"resume": map[string]any{}}
			}
			respond(map[string]any{"protocolVersion": 1, "authMethods": []map[string]string{{"id": "cursor_login"}}, "agentCapabilities": capabilities})
		case "authenticate":
			respond(map[string]any{})
		case "session/set_mode":
			respond(map[string]any{})
		case "session/new":
			recordForbiddenFixtureAction("new")
			created := map[string]any{"sessionId": "dsh-session", "modes": map[string]any{"availableModes": []map[string]string{{"id": "ask"}}}}
			if os.Getenv("AGENT_TEST_ACP_CAPS") == "no-mode" {
				delete(created, "modes")
			}
			if os.Getenv("AGENT_TEST_ACP_CAPS") == "malformed-before-valid" {
				reply, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": created})
				_, _ = os.Stdout.Write(append([]byte("{\"jsonrpc\":\n"), append(reply, '\n')...))
				continue
			}
			respond(created)
			if os.Getenv("AGENT_TEST_STALL_STDIN") == "yes" {
				time.Sleep(time.Minute)
				return
			}
		case "session/resume", "session/load":
			var loaded struct {
				SessionID string `json:"sessionId"`
			}
			json.Unmarshal(msg.Params, &loaded)
			printJSON(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": loaded.SessionID, "update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": "known-call", "kind": "execute", "locations": []map[string]string{{"path": os.TempDir()}}, "content": []any{}}}})
			printJSON(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": loaded.SessionID, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "old replay must be excluded"}}}})
			respond(map[string]any{"modes": map[string]any{"availableModes": []map[string]string{{"id": "ask"}}}})
		case "session/prompt":
			recordForbiddenFixtureAction("prompt")
			promptID = msg.ID
			var params struct {
				SessionID string `json:"sessionId"`
				Prompt    []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			}
			json.Unmarshal(msg.Params, &params)
			scenario = params.Prompt[0].Text
			sessionID = params.SessionID
			if scenario == "incomplete" {
				return
			}
			if scenario == "malformed" {
				fmt.Println("not json")
				return
			}
			if scenario == "failed" {
				respond(map[string]string{"stopReason": "refusal"})
				continue
			}
			switch scenario {
			case "prompt-error", "prompt-error-wrong-id", "prompt-error-with-result", "prompt-error-malformed":
				reply := map[string]any{"jsonrpc": "2.0", "id": msg.ID,
					"error": map[string]any{"code": -32603, "message": "synthetic prompt failure"}}
				switch scenario {
				case "prompt-error-wrong-id":
					reply["id"] = 9999
				case "prompt-error-with-result":
					reply["result"] = map[string]string{"stopReason": "end_turn"}
				case "prompt-error-malformed":
					reply["error"] = map[string]any{"message": "synthetic prompt failure"}
				}
				printJSON(reply)
				continue
			}
			if scenario == "cancel" {
				continue
			}
			if scenario == "permission-read" || scenario == "permission-edit" || scenario == "permission-outside" {
				kind := "read"
				if scenario != "permission-read" {
					kind = "edit"
				}
				cwd, _ := os.Getwd()
				location := cwd + string(os.PathSeparator) + "file.txt"
				if scenario == "permission-outside" {
					location = os.TempDir() + string(os.PathSeparator) + "outside.txt"
				}
				printJSON(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": params.SessionID, "update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": "known-call", "kind": kind, "locations": []map[string]string{{"path": location}}, "content": []map[string]any{{"type": "content", "content": map[string]string{"type": "text", "text": "typed operation pending approval"}}}}}})
				printJSON(map[string]any{"jsonrpc": "2.0", "id": "permission-1", "method": "session/request_permission", "params": map[string]any{"sessionId": params.SessionID, "toolCall": map[string]string{"toolCallId": "known-call", "title": "untrusted display"}, "options": []map[string]string{{"kind": "allow_once", "optionId": "dynamic-safe-option"}}}})
				continue
			}
			if scenario == "permission" {
				printJSON(map[string]any{"jsonrpc": "2.0", "id": "permission-1", "method": "session/request_permission", "params": map[string]any{"sessionId": params.SessionID, "toolCall": map[string]string{"toolCallId": "opaque-call"}, "options": []map[string]string{{"kind": "allow_once", "optionId": "allow-once"}}}})
				continue
			}
			if scenario == "wrong-id" {
				printJSON(map[string]any{"jsonrpc": "2.0", "id": 900, "result": map[string]string{"stopReason": "end_turn"}})
				continue
			}
			if scenario == "commentary" {
				printJSON(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"sessionId": params.SessionID, "update": map[string]any{"sessionUpdate": "agent_message_chunk",
						"content": map[string]string{"type": "text", "text": "I will inspect the source first."}}}})
			}
			printJSON(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": params.SessionID, "update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": "read-file", "kind": "read", "content": []map[string]any{{"type": "content", "content": map[string]string{"type": "text", "text": "file contents"}}}}}})
			printJSON(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": params.SessionID, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "done"}}}})
			respond(map[string]string{"stopReason": "end_turn"})
		case "session/cancel":
			printJSON(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]string{"stopReason": "cancelled"}})
		case "session/close":
			respond(map[string]any{})
		case "":
			if string(msg.ID) == `"permission-1"` {
				if strings.Contains(string(msg.Result), "selected") {
					recordForbiddenFixtureAction("allow")
					if scenario == "permission" {
						os.Exit(9)
					}
					printJSON(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": sessionID, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "done"}}}})
					printJSON(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]string{"stopReason": "end_turn"}})
					continue
				}
				printJSON(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]string{"stopReason": "refusal"}})
			}
		}
	}
}

func fixtureRequest(t *testing.T, tool, prompt string) Request {
	t.Helper()
	t.Setenv("COORDICA_AGENT_FIXTURE", "1")
	t.Setenv("COORDICA_CATALOG_STATE_DIR", t.TempDir())
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Request{Tool: tool, Executable: exe, WorkDir: t.TempDir(), Prompt: prompt}
}

func TestProtocolFixtureCannotReenterTests(t *testing.T) {
	req := fixtureRequest(t, "codex", "unused")
	for _, args := range [][]string{nil, {"unsupported-protocol"}, {"-test.run=TestDocumentedJSONProtocols"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, result, err := process.Collect(ctx, process.Spec{Executable: req.Executable, Args: args}, 1024)
		cancel()
		if err == nil || result.ExitCode != 2 || !result.TreeStopped || result.Canceled {
			t.Fatalf("protocol fixture re-entered tests: args=%q result=%+v err=%v", args, result, err)
		}
	}
}
func TestDocumentedJSONProtocols(t *testing.T) {
	for _, tool := range []string{"codex", "claude", "dsh", "cursor", "kimi", "pi"} {
		t.Run(tool, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var events []Event
			result, err := Execute(ctx, fixtureRequest(t, tool, "success"), func(event Event) { events = append(events, event) })
			if err != nil || result.OutputText != "done" || result.SessionID == "" || !result.TreeStopped {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if len(events) == 0 {
				t.Fatal("no structured events")
			}
			for _, e := range events {
				if strings.Contains(string(e.Data), "fixture-secret") {
					t.Fatal("named secret field leaked")
				}
			}
		})
	}
}
func TestExitZeroWithoutVerifiedTerminalFails(t *testing.T) {
	for _, tool := range []string{"codex", "claude", "dsh", "cursor", "kimi", "pi"} {
		for _, scenario := range []string{"incomplete", "malformed", "failed"} {
			t.Run(tool+"/"+scenario, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_, err := Execute(ctx, fixtureRequest(t, tool, scenario), nil)
				if err == nil {
					t.Fatal("unverified success accepted")
				}
			})
		}
	}
}

func TestCodexReconnectDiagnosticCanRecoverButCannotReplaceTerminal(t *testing.T) {
	for _, scenario := range []string{"reconnect", "diagnostic-only"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			result, err := Execute(ctx, fixtureRequest(t, "codex", scenario), nil)
			if scenario == "reconnect" {
				if err != nil || result.OutputText != "done" || !result.TreeStopped {
					t.Fatalf("recovered diagnostic rejected: %+v %v", result, err)
				}
			} else if err == nil {
				t.Fatal("error diagnostic alone replaced a terminal result")
			}
		})
	}
}
func TestCancellationAcrossProtocols(t *testing.T) {
	for _, tool := range []string{"codex", "claude", "dsh", "cursor", "kimi", "pi"} {
		t.Run(tool, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			guard := time.AfterFunc(5*time.Second, cancel)
			defer guard.Stop()
			result, err := Execute(ctx, fixtureRequest(t, tool, "cancel"), func(e Event) {
				if e.Type == "process.started" {
					time.AfterFunc(100*time.Millisecond, cancel)
				}
			})
			if !errors.Is(err, context.Canceled) || !result.TreeStopped {
				t.Fatalf("result=%+v err=%v", result, err)
			}
		})
	}
}

// A malformed frame must close the protocol state machine, not merely
// request asynchronous process shutdown. A buffered valid response cannot
// resurrect the handshake, produce output, or launch a prompt.
func TestACPMalformedFrameFencesBufferedValidReply(t *testing.T) {
	file := filepath.Join(t.TempDir(), "forbidden-action")
	t.Setenv("AGENT_TEST_ACP_CAPS", "malformed-before-valid")
	t.Setenv("AGENT_TEST_FORBIDDEN_ACTION", "prompt")
	t.Setenv("AGENT_TEST_FORBIDDEN_FILE", file)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	acceptedSession := false
	r, err := Execute(ctx, fixtureRequest(t, "kimi", "success"), func(e Event) {
		if e.Type == "acp.message" && strings.Contains(string(e.Data), `"sessionId":"dsh-session"`) {
			acceptedSession = true
		}
	})
	if !errors.Is(err, ErrProtocol) || !r.TreeStopped || r.SessionID != "" || r.OutputText != "" || acceptedSession {
		t.Fatalf("fault did not fence buffered reply: %+v %v accepted=%t", r, err, acceptedSession)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("prompt after fault: %v", err)
	}
}
func TestACPRejectsOpaquePermissionAndUnexpectedReply(t *testing.T) {
	for _, scenario := range []string{"permission", "wrong-id"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			denied := false
			_, err := Execute(ctx, fixtureRequest(t, "dsh", scenario), func(e Event) { denied = denied || e.Type == "permission_denied" })
			if err == nil || (scenario == "permission" && !denied) {
				t.Fatalf("err=%v denied=%v", err, denied)
			}
		})
	}
}
func TestResumeUsesExactSession(t *testing.T) {
	for _, tool := range []string{"codex", "claude", "dsh", "cursor", "kimi", "pi"} {
		t.Run(tool, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			req := fixtureRequest(t, tool, "args")
			req.ResumeSession = "exact-session"
			if tool == "pi" {
				req.ResumeSession = filepath.Join(t.TempDir(), "session.jsonl")
				header, _ := json.Marshal(map[string]string{"type": "session", "cwd": req.WorkDir})
				if err := os.WriteFile(req.ResumeSession, append(header, '\n'), 0600); err != nil {
					t.Fatal(err)
				}
			}
			result, err := Execute(ctx, req, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tool == "dsh" || tool == "cursor" || tool == "kimi" || tool == "pi" {
				if result.SessionID != req.ResumeSession {
					t.Fatal(result.SessionID)
				}
			} else if !strings.Contains(result.OutputText, "exact-session") {
				t.Fatal("resume did not pass exact session")
			}
		})
	}
}
func TestReadOnlyReviewerAndNoUnconditionalBypass(t *testing.T) {
	for _, tool := range []string{"codex", "claude"} {
		t.Run(tool, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			req := fixtureRequest(t, tool, "args")
			req.Role = "review"
			req.AllowedTools = []string{"Read", "Bash"}
			result, err := Execute(ctx, req, nil)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(result.OutputText, "bypass") {
				t.Fatal("approval bypass")
			}
			if tool == "codex" && !strings.Contains(result.OutputText, "read-only") {
				t.Fatal("missing read-only sandbox")
			}
			if tool == "claude" && !strings.Contains(result.OutputText, "Read,Glob,Grep") {
				t.Fatal("review tools unrestricted")
			}
		})
	}
}
func TestProbeIsPreflightNotCertification(t *testing.T) {
	req := fixtureRequest(t, "codex", "unused")
	cap := Probe(context.Background(), req.Tool, req.Executable)
	if !cap.Available || cap.Verified || cap.Version != "fixture 1.1.0" {
		t.Fatalf("%+v", cap)
	}
}

func TestProbeDistinguishesMissingFromInstalledButUnavailableHarness(t *testing.T) {
	r := DefaultRegistry()
	missing := r.Probe(context.Background(), "codex", filepath.Join(t.TempDir(), "missing-harness"))
	if missing.Installed || missing.Available {
		t.Fatalf("missing executable advertised as installed: %+v", missing)
	}
	t.Setenv("AGENT_TEST_VERSION", "0.0.1")
	installed := r.Probe(context.Background(), "pi", fixtureRequest(t, "pi", "unused").Executable)
	if !installed.Installed || installed.Available {
		t.Fatalf("installed but unsupported version lost installation fact: %+v", installed)
	}
}

func TestLargePromptsUseStdin(t *testing.T) {
	for _, tool := range []string{"codex", "claude"} {
		t.Run(tool, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			req := fixtureRequest(t, tool, strings.Repeat("large task instruction ", 4096))
			for _, arg := range commandArgs(req) {
				if arg == req.Prompt {
					t.Fatal("prompt present in argv")
				}
			}
			result, err := Execute(ctx, req, nil)
			if err != nil || result.OutputText != "done" {
				t.Fatalf("result=%+v err=%v", result, err)
			}
		})
	}
}

func TestPublicationAuthorityIsNotInjectedAndEventStringsAreRedacted(t *testing.T) {
	t.Setenv("GH_TOKEN", "fixture-publish-authority")
	t.Setenv("COORDICA_OWNER_TOKEN", "fixture-center-authority")
	t.Setenv("OPENAI_API_KEY", "fixture-model-authority")
	env := strings.Join(developmentEnv(), "\n")
	if strings.Contains(env, "fixture-publish-authority") || strings.Contains(env, "fixture-center-authority") {
		t.Fatal("publication or center authority injected")
	}
	if !strings.Contains(env, "OPENAI_API_KEY=fixture-model-authority") {
		t.Fatal("official model authentication discarded")
	}
	safe := SanitizeEvent(Event{Type: "error", Data: json.RawMessage(`{"message":"fixture-publish-authority fixture-center-authority fixture-model-authority node-authority","api_key":"unknown-sensitive-value"}`)}, "node-authority")
	for _, secret := range []string{"fixture-publish-authority", "fixture-center-authority", "fixture-model-authority", "node-authority", "unknown-sensitive-value"} {
		if strings.Contains(string(safe.Data), secret) {
			t.Fatal("secret retained in structured event")
		}
	}
}

func TestACPCancellationCannotBlockBehindFullInputPipe(t *testing.T) {
	t.Setenv("AGENT_TEST_STALL_STDIN", "yes")
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	req := fixtureRequest(t, "dsh", strings.Repeat("large input ", 100000))
	started := time.Now()
	result, err := Execute(ctx, req, nil)
	if !errors.Is(err, context.DeadlineExceeded) || !result.TreeStopped || time.Since(started) > 3*time.Second {
		t.Fatalf("unbounded input cancellation: %+v %v", result, err)
	}
}

func TestOptionalOutputSchemaProtocolBoundary(t *testing.T) {
	for _, tool := range []string{"codex", "claude", "dsh", "cursor", "kimi", "pi"} {
		t.Run(tool, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			req := fixtureRequest(t, tool, "args")
			// Default requests retain their existing protocol behavior.
			result, err := Execute(ctx, req, nil)
			if err != nil || strings.Contains(result.OutputText, "--output-schema") {
				t.Fatal("default schema changed launch", result, err)
			}
			req.OutputSchemaPath = filepath.Join(t.TempDir(), "trusted schema.json")
			schema := `{"type":"object","properties":{"argv":{"type":"array","items":{"type":"string"}}},"required":["argv"]}`
			if err := os.WriteFile(req.OutputSchemaPath, []byte(schema), 0600); err != nil {
				t.Fatal(err)
			}
			result, err = Execute(ctx, req, nil)
			if tool != "codex" && tool != "claude" {
				if err == nil || !strings.Contains(err.Error(), "does not support output schemas") {
					t.Fatal("unsupported schema silently accepted", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var args []string
			if tool == "claude" {
				var envelope struct {
					Argv []string `json:"argv"`
				}
				if err := json.Unmarshal([]byte(result.OutputText), &envelope); err != nil {
					t.Fatal(err)
				}
				args = envelope.Argv
			} else if err := json.Unmarshal([]byte(result.OutputText), &args); err != nil {
				t.Fatal(err)
			}
			flag, want := "--output-schema", req.OutputSchemaPath
			if tool == "claude" {
				flag, want = "--json-schema", schema
			}
			found := false
			for i, arg := range args {
				if arg == flag {
					found = i+1 < len(args) && args[i+1] == want
				}
			}
			if !found {
				t.Fatal("schema flag/path not forwarded", args)
			}
		})
	}
}
