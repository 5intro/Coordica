package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"coordica/internal/runtime"
)

func TestRuntimeSessionResultsCLI(t *testing.T) {
	const principal = localResultReader
	const token = "fixture-results-reader-secret-001"
	database, writerOutput, stderr, err := runRuntimeSessionFixture(t, "disconnect-second", token)
	assertRuntimeSessionExitError(t, err, stderr, "")
	ledger := reopenRuntimeSessionLedger(t, database)
	var receipt runtimeSessionReceipt
	if err := json.Unmarshal(writerOutput, &receipt); err != nil || receipt.RunGeneration != ledger.run.Generation ||
		receipt.TaskID != ledger.task.ID || receipt.RunID != ledger.run.ID || bytes.Contains(writerOutput, []byte(token)) ||
		bytes.Contains(stderr, []byte(token)) {
		t.Fatalf("writer did not return scoped, non-secret result coordinates: %v", err)
	}

	journal := filepath.Join(filepath.Dir(filepath.Dir(database)), "workspace", runtimeSessionJournalFile)
	beforeDB, err := os.ReadFile(database)
	if err != nil {
		t.Fatal(err)
	}
	beforeJournal, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(runtime.RunResults{TaskID: ledger.task.ID, RunID: ledger.run.ID, RunGeneration: ledger.run.Generation,
		Turns: []runtime.RunTurnResult{{Ordinal: 1, Status: "completed", Text: runtimeSessionFirstAnswer}, {Ordinal: 2, Status: "unknown"}}})
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Dir(database)
	missing := filepath.Join(filepath.Dir(data), "missing")
	for _, tc := range []struct {
		name, data, token, problem string
		generation                 int64
	}{
		{"scoped", data, token, "", ledger.run.Generation},
		{"wrong-token", data, strings.Repeat("x", 32), "runtime ledger access denied", ledger.run.Generation},
		{"stale-generation", data, token, "runtime ledger identity or version conflict", ledger.run.Generation + 1},
		{"missing-data", missing, token, "cannot open an existing runtime ledger", ledger.run.Generation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, stderr, err := callRuntimeSessionResultsCLI(t, tc.data, principal, tc.token, ledger.run, tc.generation)
			if tc.problem == "" {
				if err != nil || len(stderr) != 0 || !bytes.Equal(bytes.TrimSpace(out), want) {
					t.Fatalf("result command = %q, stderr %q, err %v; want %s", out, stderr, err, want)
				}
				return
			}
			assertRuntimeSessionExitError(t, err, stderr, tc.problem)
			if len(out) != 0 || bytes.Contains(stderr, []byte(tc.token)) || bytes.Contains(stderr, []byte(runtimeSessionNativeID)) {
				t.Fatalf("rejected read exposed data: stdout %q, stderr %q", out, stderr)
			}
		})
	}
	for path, before := range map[string][]byte{database: beforeDB, journal: beforeJournal} {
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(after, before) {
			t.Fatalf("result queries changed %s: %v", filepath.Base(path), err)
		}
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("result query created a data directory: %v", err)
	}
}

func callRuntimeSessionResultsCLI(t *testing.T, data, principal, token string, run runtime.Run, generation int64) ([]byte, []byte, error) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "runtime-session", "results", "--data", data,
		"--principal", principal, "--task", run.TaskID, "--run", run.ID, "--run-generation", strconv.FormatInt(generation, 10))
	cmd.Env = []string{runtimeSessionCLIEnv + "=1", "SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "GORACE=atexit_sleep_ms=0"}
	cmd.Stdin = strings.NewReader(token)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	return out, stderr.Bytes(), err
}
