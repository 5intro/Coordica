package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"coordica/internal/runtime"
)

const (
	dshCLIModel          = "deepseek-v4-flash"
	dshCLINativeID       = "fixture-dsh-native-session"
	dshCLIParentSecret   = "fixture-ambient-private-key-never-forwarded"
	dshCLIMarkerFile     = ".coordica-dsh-cli-fixture"
	dshCLIJournalFile    = ".coordica-dsh-cli-methods"
	dshCLISavedSession   = ".fixture-closed-session"
	dshCLIFixtureURL     = "http://127.0.0.1:34567/v1"
	dshCLIInitialMethods = "initialize\nsession/new\nsession/close\n"
	dshCLIResumeMethods  = "initialize\nsession/resume\nsession/close\n"
)

func init() {
	// The existing TestMain takes the real CLI path. This test-only carrier
	// uses fixed native argv and a CWD marker because ACP gets a clean env.
	if len(os.Args) == 5 && os.Args[1] == "--profile" && os.Args[2] == "acp" && os.Args[3] == "--patch" {
		if mode, err := os.ReadFile(dshCLIMarkerFile); err == nil {
			os.Exit(dshCLIFixturePeer(string(mode)))
		}
	}
}

type dshCLIFixtureFrame struct {
	JSONRPC string
	ID      uint64
	Method  string
	Params  struct {
		ProtocolVersion int
		CWD             string
		SessionID       string
		MCPServers      []json.RawMessage
		Prompt          []struct{ Type, Text string }
	}
}

func dshCLIFixturePeer(mode string) int {
	if !filepath.IsAbs(os.Args[4]) || os.Getenv("DEEPSEEK_API_KEY") != "mock-key" ||
		os.Getenv("DEEPSEEK_BASE_URL") != dshCLIFixtureURL || os.Getenv("DSH_TELEMETRY_DISABLED") != "1" {
		return 2
	}
	home := os.Getenv("HOME")
	storage := os.Getenv("DSH_CONFORMANCE_PERSISTENCE_ROOT")
	if !filepath.IsAbs(home) || !strings.HasPrefix(filepath.Base(home), "launch-") || !filepath.IsAbs(storage) ||
		os.Getenv("DSH_HOME") != filepath.Join(home, "dsh") || os.Getenv("DSH_AGENTS_HOME") != filepath.Join(home, "agents") {
		return 2
	}
	for _, key := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", runtimeSessionCLIEnv} {
		if _, present := os.LookupEnv(key); present {
			return 2
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return 2
	}
	journal, err := os.OpenFile(dshCLIJournalFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return 3
	}
	defer journal.Close()
	saved := filepath.Join(storage, dshCLISavedSession)
	record := cwd + "\n" + dshCLINativeID
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 4096), 256<<10)
	emit := json.NewEncoder(os.Stdout)
	options := []map[string]any{{
		"id": "model", "name": "Model", "type": "select", "category": "model",
		"currentValue": `["deepseek-official","` + dshCLIModel + `"]`,
		"options":      []map[string]string{{"value": `["deepseek-official","` + dshCLIModel + `"]`, "name": "Fixture model"}},
	}}
	closed := false
	for scanner.Scan() {
		var frame dshCLIFixtureFrame
		if json.Unmarshal(scanner.Bytes(), &frame) != nil || frame.JSONRPC != "2.0" || closed {
			return 4
		}
		if _, err := fmt.Fprintln(journal, frame.Method); err != nil {
			return 3
		}
		if frame.Method == "session/prompt" && validDshCLIFixturePrompt(frame) {
			answer := "fixture-answer-to-" + frame.Params.Prompt[0].Text
			for _, character := range answer {
				update := map[string]any{"sessionId": dshCLINativeID, "update": map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]string{"type": "text", "text": string(character)},
				}}
				if err := emit.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": update}); err != nil {
					return 5
				}
			}
		}
		result, action := dshCLIFixtureResult(frame, mode, cwd, saved, record, options)
		switch action {
		case "drop":
			return 0 // The observed request loses its response.
		case "close":
			closed = true
		case "reply":
		default:
			return 4
		}
		if err := emit.Encode(map[string]any{"jsonrpc": "2.0", "id": frame.ID, "result": result}); err != nil {
			return 5
		}
	}
	if scanner.Err() != nil || !closed || mode == "unclean-exit" {
		return 6
	}
	return 0
}

func dshCLIFixtureResult(frame dshCLIFixtureFrame, mode, cwd, saved, record string, options []map[string]any) (any, string) {
	switch frame.Method {
	case "initialize":
		if frame.ID == 1 && frame.Params.ProtocolVersion == 1 {
			return json.RawMessage(`{
 "protocolVersion":1,"agentInfo":{"name":"deepseek-harness-acp","version":"0.0.1"},"authMethods":[],
 "agentCapabilities":{"sessionCapabilities":{"resume":{},"close":{}}}}
`), "reply"
		}
	case "session/new", "session/resume":
		if frame.ID != 2 || frame.Params.CWD != cwd || frame.Params.MCPServers == nil || len(frame.Params.MCPServers) != 0 {
			break
		}
		if frame.Method == "session/new" && frame.Params.SessionID == "" {
			return map[string]any{"sessionId": dshCLINativeID, "configOptions": options}, "reply"
		}
		if frame.Method == "session/resume" && frame.Params.SessionID == dshCLINativeID {
			retained, err := os.ReadFile(saved)
			if err != nil || string(retained) != record {
				break
			}
			if mode == "lost-resume-ack" {
				return nil, "drop"
			}
			return map[string]any{"configOptions": options}, "reply"
		}
	case "session/prompt":
		if validDshCLIFixturePrompt(frame) {
			if mode == "lost-prompt-ack" {
				return nil, "drop"
			}
			return map[string]string{"stopReason": "end_turn"}, "reply"
		}
	case "session/close":
		if (frame.ID == 3 || frame.ID == 4) && frame.Params.SessionID == dshCLINativeID {
			if err := os.WriteFile(saved, []byte(record), 0600); err == nil {
				return map[string]any{}, "close"
			}
		}
	}
	return nil, ""
}

func validDshCLIFixturePrompt(frame dshCLIFixtureFrame) bool {
	return frame.ID == 3 && frame.Params.SessionID == dshCLINativeID && len(frame.Params.Prompt) == 1 &&
		frame.Params.Prompt[0].Type == "text" && frame.Params.Prompt[0].Text != ""
}

type dshCLIHostFixture struct {
	Version     int    `json:"version"`
	Role        string `json:"role"`
	Executable  string `json:"executable"`
	Workspace   string `json:"workspace"`
	Model       string `json:"model"`
	LoopbackURL string `json:"loopback_url"`
}

type dshCLIReceiptFixture struct {
	TaskID            string `json:"task_id"`
	RunID             string `json:"run_id"`
	BindingID         string `json:"binding_id"`
	NativeSessionID   string `json:"native_session_id"`
	BindingGeneration int64  `json:"binding_generation"`
	BindingState      string `json:"binding_state"`
	NativeDisposition string `json:"native_disposition"`
	TreeStopped       bool   `json:"tree_stopped"`
	ReleaseID         string `json:"release_id"`
}

type dshCLIAccessFixture struct {
	BindingID  string `json:"binding_id"`
	HostDigest string `json:"host_digest"`
	Token      string `json:"token"`
}

type dshCLIFixture struct {
	root, data, host, access, database, journal string
	config                                      dshCLIHostFixture
}

func newDshCLIFixture(t *testing.T) dshCLIFixture {
	t.Helper()
	root := newDshRuntimeTestRoot(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		t.Fatal(err)
	}
	data, workspace := filepath.Join(root, "data"), filepath.Join(root, "workspace")
	for _, path := range []string{data, workspace} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	config := dshCLIHostFixture{Version: 1, Role: "local-dsh-loopback", Executable: executable,
		Workspace: workspace, Model: dshCLIModel, LoopbackURL: dshCLIFixtureURL}
	fixture := dshCLIFixture{root: root, data: data, host: filepath.Join(data, "dsh-host.json"),
		access: filepath.Join(data, "dsh-runtime", "access.json"), database: filepath.Join(data, "dsh-runtime", "runtime.db"),
		journal: filepath.Join(workspace, dshCLIJournalFile), config: config}
	writeDshCLIFixtureJSON(t, fixture.host, config)
	if err := os.WriteFile(filepath.Join(workspace, dshCLIMarkerFile), []byte("normal"), 0600); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func writeDshCLIFixtureJSON(t *testing.T, path string, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func readDshCLIFixtureFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (f dshCLIFixture) credential(t *testing.T, bindingID string) dshCLIAccessFixture {
	t.Helper()
	info, err := os.Lstat(f.access)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatal("CLI did not persist private regular access", err)
	}
	var access dshCLIAccessFixture
	if err := json.Unmarshal(readDshCLIFixtureFile(t, f.access), &access); err != nil ||
		access.BindingID != bindingID || access.HostDigest == "" || len(access.Token) < 32 {
		t.Fatal("CLI did not persist a binding-scoped access credential")
	}
	return access
}

func (f dshCLIFixture) call(t *testing.T, mode, token string, flags ...string) (stdout, stderr []byte, err error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	args := append([]string{"runtime-session", "dsh", mode, "--data", f.data}, flags...)
	cmd := exec.CommandContext(ctx, f.config.Executable, args...)
	cmd.Dir = f.root
	cmd.Env = []string{runtimeSessionCLIEnv + "=1", "GORACE=atexit_sleep_ms=0",
		"HOME=" + filepath.Join(f.root, "inherited-home"), "DSH_HOME=" + filepath.Join(f.root, "inherited-dsh"),
		"DEEPSEEK_API_KEY=" + dshCLIParentSecret, "OPENAI_API_KEY=" + dshCLIParentSecret,
		"ANTHROPIC_API_KEY=" + dshCLIParentSecret}
	var out, diagnostic bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diagnostic
	err = cmd.Run()
	stdout, stderr = out.Bytes(), diagnostic.Bytes()
	secrets := []string{token, dshCLIParentSecret}
	if raw, err := os.ReadFile(f.access); err == nil {
		var access dshCLIAccessFixture
		if json.Unmarshal(raw, &access) == nil {
			secrets = append(secrets, access.Token)
		}
	}
	for _, secret := range secrets {
		if secret != "" && (bytes.Contains(stdout, []byte(secret)) || bytes.Contains(stderr, []byte(secret))) {
			t.Fatal("private credential reached CLI output")
		}
	}
	if ctx.Err() != nil {
		t.Fatal("CLI child did not exit within its deadline")
	}
	return stdout, stderr, err
}

func (f dshCLIFixture) successful(t *testing.T, mode, token string, flags ...string) dshCLIReceiptFixture {
	t.Helper()
	out, stderr, err := f.call(t, mode, token, flags...)
	if err != nil {
		t.Fatalf("dsh %s failed: %v\n%s", mode, err, stderr)
	}
	var receipt dshCLIReceiptFixture
	if err := json.Unmarshal(out, &receipt); err != nil || receipt.TaskID == "" || receipt.RunID == "" ||
		receipt.BindingID == "" || receipt.NativeSessionID != dshCLINativeID || receipt.BindingGeneration <= 0 ||
		receipt.BindingState != "released" || receipt.NativeDisposition != "session_stopped" || !receipt.TreeStopped || receipt.ReleaseID == "" {
		t.Fatalf("dsh %s did not print a complete release receipt: %+v %v", mode, receipt, err)
	}
	return receipt
}

func (f dshCLIFixture) failedResume(t *testing.T, token, release string) {
	t.Helper()
	f.failed(t, "resume", token, "--release", release)
}

func (f dshCLIFixture) failed(t *testing.T, mode, token string, flags ...string) {
	t.Helper()
	out, _, err := f.call(t, mode, token, flags...)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("invalid or uncertain %s did not fail the CLI: %v", mode, err)
	}
	var result dshCLIReceiptFixture
	if json.Unmarshal(out, &result) == nil && result.ReleaseID != "" {
		t.Fatal("failed command printed a new release receipt")
	}
}

func (f dshCLIFixture) methods(t *testing.T, want string) {
	t.Helper()
	raw := readDshCLIFixtureFile(t, f.journal)
	if string(raw) != want {
		t.Fatalf("dsh wire methods = %q, want %q", raw, want)
	}
}

func assertDshCLIReleased(t *testing.T, snapshot runtimeSessionLedgerFixture, receipt dshCLIReceiptFixture, commandCount int) {
	t.Helper()
	binding := snapshot.binding
	if snapshot.task.ID != receipt.TaskID || snapshot.task.CurrentRunID != receipt.RunID ||
		snapshot.run.ID != receipt.RunID || snapshot.run.TaskID != receipt.TaskID || snapshot.run.NativeDisposition != "session_stopped" ||
		binding.TaskID != receipt.TaskID || binding.RunID != receipt.RunID || binding.ID != receipt.BindingID ||
		binding.NativeID != (runtime.NativeSessionID{Harness: "dsh", Value: dshCLINativeID}) ||
		binding.Generation != receipt.BindingGeneration || binding.State != "released" || !binding.CleanupStopped ||
		binding.CommandID != receipt.ReleaseID || len(snapshot.turns) != 0 || len(snapshot.commands) != commandCount {
		t.Fatal("CLI release receipt disagrees with reopened SQLite")
	}
	for _, command := range snapshot.commands {
		if command.ID == receipt.ReleaseID && command.Operation == "release" && command.State == "completed" &&
			command.Stop.SessionClosed && recordedRuntimeSessionStop(binding, command) {
			return
		}
	}
	t.Fatal("reopened SQLite lacks a scoped orderly shutdown receipt")
}

func TestRuntimeSessionDshCLIStartResume(t *testing.T) {
	f := newDshCLIFixture(t)
	first := f.successful(t, "start", "", "--title", "fixture dsh task")
	f.methods(t, dshCLIInitialMethods)
	original := reopenRuntimeSessionLedger(t, f.database)
	assertDshCLIReleased(t, original, first, 2)
	access := f.credential(t, first.BindingID)
	second := f.successful(t, "resume", access.Token, "--release", first.ReleaseID)
	f.methods(t, dshCLIInitialMethods+dshCLIResumeMethods)
	if second.TaskID != first.TaskID || second.RunID != first.RunID || second.NativeSessionID != first.NativeSessionID ||
		second.BindingID != first.BindingID || second.BindingGeneration != first.BindingGeneration+1 || second.ReleaseID == first.ReleaseID {
		t.Fatalf("CLI resume changed durable or native identity: %+v %+v", first, second)
	}
	resumed := reopenRuntimeSessionLedger(t, f.database)
	assertDshCLIReleased(t, resumed, second, 4)
	if original.binding.OwnerID == resumed.binding.OwnerID || f.credential(t, first.BindingID) != access {
		t.Fatal("resume did not acquire a new native process owner with the existing scoped access")
	}
	var resumedCommands int
	for _, command := range resumed.commands {
		if command.Operation == "resume" && command.State == "completed" && command.PriorReleaseID == first.ReleaseID &&
			command.Generation == second.BindingGeneration && command.Observed.ID == original.binding.NativeID {
			resumedCommands++
		}
	}
	if resumedCommands != 1 {
		t.Fatal("reopened SQLite did not retain one resume linked to the prior release")
	}
	f.failedResume(t, access.Token, first.ReleaseID)
	f.failed(t, "start", access.Token, "--title", "duplicate start")
	f.methods(t, dshCLIInitialMethods+dshCLIResumeMethods)
	assertDshCLIReleased(t, reopenRuntimeSessionLedger(t, f.database), second, 4)
}

func TestRuntimeSessionDshCLILostResumeAckStaysUnknown(t *testing.T) {
	f := newDshCLIFixture(t)
	first := f.successful(t, "start", "", "--title", "lost ACK fixture")
	access := f.credential(t, first.BindingID)
	if err := os.WriteFile(filepath.Join(f.config.Workspace, dshCLIMarkerFile), []byte("lost-resume-ack"), 0600); err != nil {
		t.Fatal(err)
	}
	f.failedResume(t, access.Token, first.ReleaseID)
	want := dshCLIInitialMethods + "initialize\nsession/resume\n"
	f.methods(t, want)
	stored := reopenRuntimeSessionLedger(t, f.database)
	binding := stored.binding
	if binding.ID != first.BindingID || binding.TaskID != first.TaskID || binding.RunID != first.RunID ||
		binding.NativeID != (runtime.NativeSessionID{Harness: "dsh", Value: first.NativeSessionID}) ||
		binding.State != "unknown" || binding.Generation != first.BindingGeneration+1 ||
		stored.run.NativeDisposition != "session_unknown" || len(stored.commands) != 3 || len(stored.turns) != 0 {
		t.Fatal("lost acknowledgement did not preserve the original binding as unknown")
	}
	var preserved bool
	for _, command := range stored.commands {
		if command.ID == binding.CommandID && command.PriorReleaseID == first.ReleaseID &&
			command.Operation == "resume" && command.State == "unknown" {
			preserved = true
		}
	}
	if !preserved {
		t.Fatal("lost acknowledgement did not retain the original claimed command")
	}
	f.failedResume(t, access.Token, first.ReleaseID)
	f.methods(t, want)
	after := reopenRuntimeSessionLedger(t, f.database)
	if after.binding != binding || len(after.commands) != len(stored.commands) {
		t.Fatal("retry changed the unknown binding or added a command")
	}
}

func TestRuntimeSessionDshCLIRejectsChangedHostOrAccessBeforeNativeIO(t *testing.T) {
	f := newDshCLIFixture(t)
	first := f.successful(t, "start", "", "--title", "fixture authority")
	access := f.credential(t, first.BindingID)
	t.Run("changed-host-target", func(t *testing.T) {
		restoreDshCLIFile(t, f.host)
		cfg := f.config
		cfg.Model = "other-model"
		writeDshCLIFixtureJSON(t, f.host, cfg)
		f.failedResume(t, access.Token, first.ReleaseID)
		f.methods(t, dshCLIInitialMethods)
	})
	t.Run("wrong-token", func(t *testing.T) {
		restoreDshCLIFile(t, f.access)
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(readDshCLIFixtureFile(t, f.access), &obj); err != nil {
			t.Fatal("invalid access file")
		}
		invalid := strings.Repeat("0", len(access.Token))
		obj["token"], _ = json.Marshal(invalid)
		writeDshCLIFixtureJSON(t, f.access, obj)
		f.failedResume(t, invalid, first.ReleaseID)
		f.methods(t, dshCLIInitialMethods)
	})
	for _, scenario := range []struct{ name, path string }{{"public-access", f.access}, {"public-host", f.host}} {
		t.Run(scenario.name, func(t *testing.T) {
			restoreDshCLIFile(t, scenario.path)
			if err := os.Chmod(scenario.path, 0644); err != nil {
				t.Fatal(err)
			}
			f.failedResume(t, access.Token, first.ReleaseID)
			f.methods(t, dshCLIInitialMethods)
		})
	}
	t.Run("symlinked-access", func(t *testing.T) {
		restoreDshCLIFile(t, f.access)
		copyPath := filepath.Join(f.root, "access-copy")
		if err := os.Rename(f.access, copyPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(copyPath, f.access); err != nil {
			t.Fatal(err)
		}
		f.failedResume(t, access.Token, first.ReleaseID)
		f.methods(t, dshCLIInitialMethods)
	})
	assertDshCLIReleased(t, reopenRuntimeSessionLedger(t, f.database), first, 2)
}

func TestRuntimeSessionDshCLIRejectsMissingOrReplacedWorkspaceAndStorage(t *testing.T) {
	f := newDshCLIFixture(t)
	first := f.successful(t, "start", "", "--title", "fixture identity")
	access := f.credential(t, first.BindingID)
	storage := filepath.Join(filepath.Dir(f.database), "native", "sessions")
	for _, target := range []struct{ name, path string }{
		{name: "workspace", path: f.config.Workspace},
		{name: "jsonl-storage", path: storage},
	} {
		t.Run(target.name, func(t *testing.T) {
			original := target.path + "-original"
			if err := os.Rename(target.path, original); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(target.path); err != nil {
					t.Error(err)
				}
				if err := os.Rename(original, target.path); err != nil {
					t.Error(err)
				}
			})

			f.failedResume(t, access.Token, first.ReleaseID)
			if _, err := os.Lstat(target.path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("resume recreated or touched missing %s: %v", target.name, err)
			}

			if err := os.Mkdir(target.path, 0700); err != nil {
				t.Fatal(err)
			}
			if target.path == storage {
				// Identical saved bytes under a replacement inode do not
				// preserve the host identity of the original store.
				raw := readDshCLIFixtureFile(t, filepath.Join(original, dshCLISavedSession))
				if err := os.WriteFile(filepath.Join(storage, dshCLISavedSession), raw, 0600); err != nil {
					t.Fatal(err)
				}
				f.methods(t, dshCLIInitialMethods)
			} else {
				if err := os.WriteFile(filepath.Join(target.path, dshCLIMarkerFile), []byte("normal"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			f.failedResume(t, access.Token, first.ReleaseID)
			if target.path == storage {
				f.methods(t, dshCLIInitialMethods)
			} else if _, err := os.Lstat(f.journal); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("replacement workspace received native traffic: %v", err)
			}
			assertDshCLIReleased(t, reopenRuntimeSessionLedger(t, f.database), first, 2)
		})
	}
	f.successful(t, "resume", access.Token, "--release", first.ReleaseID)
	f.methods(t, dshCLIInitialMethods+dshCLIResumeMethods)
}

func TestRuntimeSessionDshCLIRequiresOrderlyExitAfterCloseAck(t *testing.T) {
	f := newDshCLIFixture(t)
	if err := os.WriteFile(filepath.Join(f.config.Workspace, dshCLIMarkerFile), []byte("unclean-exit"), 0600); err != nil {
		t.Fatal(err)
	}
	out, stderr, err := f.call(t, "start", "", "--title", "close ACK and unclean exit")
	if err == nil || len(out) != 0 || !bytes.Contains(stderr, []byte("stop is unconfirmed")) {
		t.Fatalf("unclean exit returned a release receipt: %v %s %s", err, out, stderr)
	}
	f.methods(t, dshCLIInitialMethods)
	stored := reopenRuntimeSessionLedger(t, f.database)
	if stored.binding.State != "unknown" || stored.run.NativeDisposition != "session_unknown" {
		t.Fatal("close ACK without a clean exit became a resumable release")
	}
	if _, err := os.Lstat(f.access); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unconfirmed release produced access state")
	}
	f.failedResume(t, "", stored.binding.CommandID)
	f.methods(t, dshCLIInitialMethods)
}

func restoreDshCLIFile(t *testing.T, path string) {
	t.Helper()
	raw := readDshCLIFixtureFile(t, path)
	t.Cleanup(func() {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Error(err)
			return
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Error(err)
		}
	})
}
