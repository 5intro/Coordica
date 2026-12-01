package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"coordica/internal/runtime"
	"coordica/internal/store"
)

func TestRuntimeSessionCLI(t *testing.T) {
	for _, scenario := range []string{"matching-before-response", "matching-after-response", "foreign-only"} {
		t.Run(scenario, func(t *testing.T) {
			database, stdout, stderr, err := runRuntimeSessionFixture(t, scenario)
			if scenario == "foreign-only" {
				assertRuntimeSessionExitError(t, err, stderr, "context deadline exceeded")
			} else if err != nil {
				t.Fatalf("runtime-session failed: %v\n%s", err, stderr)
			}
			var receipt runtimeSessionReceipt
			if err := json.Unmarshal(stdout, &receipt); err != nil {
				t.Fatalf("invalid receipt: %v\n%s", err, stdout)
			}
			if receipt.TaskID == "" || receipt.RunID == "" || receipt.BindingID == "" || receipt.BindingState != "released" ||
				receipt.NativeDisposition != "session_stopped" || !receipt.TreeStopped {
				t.Fatalf("missing actual release evidence: %+v", receipt)
			}
			ledger := reopenRuntimeSessionLedger(t, database)
			binding := ledger.binding
			native := runtime.NativeSessionID{Harness: "codex", Value: runtimeSessionNativeID}
			if ledger.task.ID != receipt.TaskID || ledger.task.Title != "fixture task" || ledger.task.CurrentRunID != receipt.RunID ||
				ledger.task.RunGeneration != ledger.run.Generation || ledger.run.ID != receipt.RunID || ledger.run.TaskID != receipt.TaskID ||
				ledger.run.NativeDisposition != receipt.NativeDisposition || ledger.run.Target.Model != runtimeSessionModel ||
				binding.ID != receipt.BindingID || binding.TaskID != receipt.TaskID || binding.RunID != receipt.RunID ||
				binding.RunGeneration != ledger.run.Generation || binding.State != receipt.BindingState ||
				!binding.CleanupStopped || binding.NativeID != native {
				t.Fatalf("reopened ledger contradicts the CLI receipt: %+v", ledger)
			}
			if len(ledger.commands) != 2 {
				t.Fatalf("expected exactly one create and release, got %+v", ledger.commands)
			}
			create, release := ledger.commands[0], ledger.commands[1]
			if create.Operation != "create" || create.State != "completed" || create.Observed.Outcome != "confirmed" ||
				create.Observed.ID != native || release.Operation != "release" || release.State != "completed" ||
				release.ID != binding.CommandID || !recordedRuntimeSessionStop(binding, release) {
				t.Fatalf("missing scoped creation/release receipts: %+v", ledger.commands)
			}
			startup := receipt.Startup
			if scenario == "foreign-only" {
				if startup != nil {
					t.Fatalf("foreign thread fabricated startup evidence: %+v", startup)
				}
				return
			}
			if startup == nil || startup.Method != "thread/started" || startup.TaskID != receipt.TaskID || startup.RunID != receipt.RunID ||
				startup.RunGeneration != ledger.run.Generation || startup.BindingID != receipt.BindingID ||
				startup.BindingGeneration != binding.Generation || startup.NativeID != native {
				t.Fatalf("startup event was not attributed to the confirmed native thread and ledger identity: %+v", startup)
			}
		})
	}
}

func TestRuntimeSessionCLIBadInitializationPreservesStop(t *testing.T) {
	database, stdout, stderr, err := runRuntimeSessionFixture(t, "bad-initialize")
	assertRuntimeSessionExitError(t, err, stderr, "Codex app-server initialization failed")
	if len(stdout) != 0 {
		t.Fatalf("initialization failure returned a startup receipt: %s", stdout)
	}
	ledger := reopenRuntimeSessionLedger(t, database)
	if len(ledger.commands) != 1 {
		t.Fatalf("failed initialization invoked another command: %+v", ledger.commands)
	}
	create := ledger.commands[0]
	if create.Operation != "create" || create.State != "completed" || create.Observed.Outcome != "not_sent" ||
		ledger.binding.State != "unbound" || ledger.binding.NativeID != (runtime.NativeSessionID{}) || !ledger.binding.CleanupStopped ||
		ledger.run.NativeDisposition != "not_started" || !recordedRuntimeSessionStop(ledger.binding, create) {
		t.Fatalf("failed initialization lost its original scoped cleanup evidence: %+v", ledger)
	}
}

func TestRuntimeSessionRejectsMissingExecutableBeforeState(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "ledger")
	err := run(t.Context(), []string{"runtime-session", "--data", data, "--workspace", root,
		"--codex", filepath.Join(root, "missing-codex"), "--model", runtimeSessionModel, "--title", "fixture task"})
	if err == nil || !strings.Contains(err.Error(), "Codex executable must be an existing file") {
		t.Fatalf("missing executable did not fail preflight: %v", err)
	}
	assertNoRuntimeSessionState(t, data)
}

func TestRuntimeSessionRejectsInvalidModelAndTitleBeforeState(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const title = "fixture task"
	for _, tc := range []struct{ name, model, title, flag string }{
		{"model-with-space", "wrong model", title, "--model"},
		{"model-too-long", strings.Repeat("m", 129), title, "--model"},
		{"blank-title", runtimeSessionModel, " ", "--title"},
		{"title-too-long", runtimeSessionModel, strings.Repeat("t", 513), "--title"},
		{"title-invalid-utf8", runtimeSessionModel, "invalid\xff", "--title"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			data := filepath.Join(root, "ledger")
			err := run(t.Context(), []string{"runtime-session", "--data", data, "--workspace", root,
				"--codex", bin, "--model", tc.model, "--title", tc.title})
			if err == nil || !strings.Contains(err.Error(), "runtime-session "+tc.flag+" must") {
				t.Fatalf("invalid %s did not fail preflight: %v", tc.flag, err)
			}
			assertNoRuntimeSessionState(t, data)
		})
	}
}

func TestRuntimeSessionRejectsUnusableExecutableBeforeState(t *testing.T) {
	root := t.TempDir()
	data, bin := filepath.Join(root, "ledger"), filepath.Join(root, "not-executable")
	if err := os.WriteFile(bin, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if goruntime.GOOS == "windows" {
		t.Setenv("PATHEXT", ".EXE")
		if err := os.WriteFile(bin+".exe", []byte("adjacent candidate"), 0600); err != nil {
			t.Fatal(err)
		}
		if found, err := exec.LookPath(bin); err != nil || found != bin+".exe" {
			t.Fatalf("fixture does not exercise Windows extension fallback: %q, %v", found, err)
		}
	}
	err := run(t.Context(), []string{"runtime-session", "--data", data, "--workspace", root,
		"--codex", bin, "--model", runtimeSessionModel, "--title", "fixture task"})
	if err == nil || !strings.Contains(err.Error(), "Codex executable must be accessible at the exact --codex path") {
		t.Fatalf("unusable executable did not fail preflight: %v", err)
	}
	assertNoRuntimeSessionState(t, data)
}

func assertNoRuntimeSessionState(t *testing.T, data string) {
	t.Helper()
	if _, err := os.Lstat(data); !os.IsNotExist(err) {
		t.Fatalf("preflight created runtime state: %v", err)
	}
}

func assertRuntimeSessionExitError(t *testing.T, err error, stderr []byte, want string) {
	t.Helper()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(stderr), want) {
		t.Fatalf("runtime-session exit error = %v, expected exit 1 with %q\n%s", err, want, stderr)
	}
}

func runRuntimeSessionFixture(t *testing.T, scenario string) (string, []byte, []byte, error) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, runtimeSessionScenarioFile), []byte(scenario), 0600); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "ledger")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "runtime-session", "--data", data, "--workspace", workspace,
		"--codex", executable, "--model", runtimeSessionModel, "--title", "fixture task")
	cmd.Dir = root
	inheritedHome := filepath.Join(root, "inherited-home")
	cmd.Env = []string{runtimeSessionCLIEnv + "=1", "OPENAI_API_KEY=" + runtimeSessionParentSecret,
		"CODEX_API_KEY=" + runtimeSessionParentSecret, "CODEX_HOME=" + inheritedHome, "HOME=" + inheritedHome,
		"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "GORACE=atexit_sleep_ms=0"}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	commandErr := cmd.Run()
	journal, err := os.ReadFile(filepath.Join(workspace, runtimeSessionJournalFile))
	if err != nil {
		t.Fatalf("fixture never recorded the handshake: %v (CLI: %v)\n%s", err, commandErr, stderr.Bytes())
	}
	want := "initialize\ninitialized\nthread/start\n"
	if scenario == "bad-initialize" {
		want = "initialize\n"
	}
	if string(journal) != want {
		t.Fatalf("native methods: got %q, want %q (CLI: %v)\n%s", journal, want, commandErr, stderr.Bytes())
	}
	for _, marker := range []string{runtimeSessionForeignID, runtimeSessionPrivate, runtimeSessionParentSecret} {
		if bytes.Contains(stdout.Bytes(), []byte(marker)) || bytes.Contains(stderr.Bytes(), []byte(marker)) {
			t.Fatalf("raw native or parent data reached CLI output: %q", marker)
		}
	}
	return filepath.Join(data, "runtime.db"), stdout.Bytes(), stderr.Bytes(), commandErr
}

type runtimeSessionLedgerFixture struct {
	task     runtime.Task
	run      runtime.Run
	binding  runtime.Binding
	commands []runtime.BindingCommand
}

func reopenRuntimeSessionLedger(t *testing.T, path string) runtimeSessionLedgerFixture {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var ledger runtimeSessionLedgerFixture
	err = db.View(t.Context(), func(tx *store.Tx) error {
		tasks, taskErr := store.List[runtime.Task](tx, "runtime.task")
		runs, runErr := store.List[runtime.Run](tx, "runtime.run")
		bindings, bindingErr := store.List[runtime.Binding](tx, "runtime.binding")
		commands, commandErr := store.List[runtime.BindingCommand](tx, "runtime.binding-command")
		if err := errors.Join(taskErr, runErr, bindingErr, commandErr); err != nil {
			return err
		}
		if len(tasks) != 1 || len(runs) != 1 || len(bindings) != 1 {
			return errors.New("expected one persisted Task, Run and Binding")
		}
		ledger = runtimeSessionLedgerFixture{task: tasks[0], run: runs[0], binding: bindings[0], commands: commands}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return ledger
}

func recordedRuntimeSessionStop(binding runtime.Binding, command runtime.BindingCommand) bool {
	return command.BindingID == binding.ID && command.OwnerID == binding.OwnerID && command.Generation == binding.Generation &&
		command.Stop.BindingID == binding.ID && command.Stop.OwnerID == binding.OwnerID && command.Stop.NativeID == binding.NativeID &&
		command.Stop.TreeStopped
}
