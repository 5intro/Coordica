package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"coordica/internal/agent"
)

const leaderCatalogAcceptanceEnv = "CATALOG_ACCEPTANCE_FIXTURE=1"
const leaderCatalogAcceptanceCodexModel = "fixture-codex-model"

func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "runtime-session":
			if os.Getenv(runtimeSessionCLIEnv) == "1" {
				main()
				os.Exit(0)
			}
		case "app-server":
			if scenario, err := os.ReadFile(runtimeSessionScenarioFile); err == nil {
				os.Exit(runtimeSessionFixturePeer(string(scenario)))
			}
		}
	}
	if os.Getenv("CATALOG_ACCEPTANCE_FIXTURE") == "1" && len(os.Args) > 1 {
		switch os.Args[1] {
		case "ctl":
			main()
			os.Exit(0)
		case "serve":
			// Closing stdin lets the parent stop the center cleanly on every OS.
			ctx, cancel := context.WithCancel(context.Background())
			go func() {
				_, _ = io.Copy(io.Discard, os.Stdin)
				cancel()
			}()
			slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
			if err := run(ctx, os.Args[1:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		case "--version":
			fmt.Println("codex-fixture 1.0.0")
			os.Exit(0)
		case "app-server":
			os.Exit(leaderCatalogAcceptanceCodexPeer())
		}
	}
	os.Exit(m.Run())
}

// This hand-written fixture speaks only the catalog subset of Codex app-server.
func leaderCatalogAcceptanceCodexPeer() int {
	scanner := bufio.NewScanner(os.Stdin)
	emit := json.NewEncoder(os.Stdout)
	for _, method := range []string{"initialize", "initialized", "model/list"} {
		var request struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		if !scanner.Scan() || json.Unmarshal(scanner.Bytes(), &request) != nil || request.Method != method {
			return 2
		}
		var result any
		switch method {
		case "initialize":
			result = map[string]string{"userAgent": "catalog-fixture"}
		case "initialized":
			continue // JSON-RPC notification
		case "model/list":
			result = map[string]any{"data": []any{map[string]any{
				"model": leaderCatalogAcceptanceCodexModel, "displayName": "Codex Catalog Fixture",
				"defaultReasoningEffort":    "ultra",
				"supportedReasoningEfforts": []map[string]string{{"reasoningEffort": "ultra"}},
			}}}
		}
		if err := emit.Encode(map[string]any{"id": request.ID, "result": result}); err != nil {
			return 3
		}
	}
	return 0
}

func leaderCatalogAcceptanceACPArgs(mode string) []string {
	return []string{"-test.run=^TestLeaderProtocolFixture$", "--", "coordica-leader-fixture", mode}
}

type leaderCatalogAcceptance struct {
	root, executable, origin string
	stop                     func()
}

func (f leaderCatalogAcceptance) child(ctx context.Context, subcommand string, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, f.executable, append([]string{subcommand}, args...)...)
	cmd.Dir = f.root
	cmd.Env = []string{leaderCatalogAcceptanceEnv, "HOME=" + f.root, "USERPROFILE=" + f.root,
		"COORDICA_CATALOG_STATE_DIR=" + filepath.Join(f.root, "catalog"),
		"TMPDIR=" + f.root, "TMP=" + f.root, "TEMP=" + f.root, "PATH=", "NO_PROXY=127.0.0.1",
		"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "GORACE=atexit_sleep_ms=0"}
	return cmd
}

func (f leaderCatalogAcceptance) command(ctx context.Context, subcommand string, args []string, body string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := f.child(ctx, subcommand, args)
	cmd.Stdin = strings.NewReader(body)
	return cmd.CombinedOutput()
}

func (f *leaderCatalogAcceptance) start(t *testing.T, toolsFile string) {
	t.Helper()
	args := []string{"--data", filepath.Join(f.root, "center"), "--listen", "127.0.0.1:0",
		"--console-listen", "127.0.0.1:0", "--leader-tools-file", toolsFile, "--leader-executable", f.executable}
	// Explicit missing paths also prevent probes of desktop installations outside PATH.
	for _, definition := range agent.BuiltinDefinitions() {
		if definition.ID != "codex" {
			args = append(args, "--leader-tool-executable", definition.ID+"="+filepath.Join(f.root, "absent-tool.exe"))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	cmd := f.child(ctx, "serve", args)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "center.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		_ = input.Close()
		t.Fatal(err)
	}
	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()
	f.stop = sync.OnceFunc(func() {
		_ = input.Close()
		select {
		case <-done:
		case <-time.After(12 * time.Second):
			cancel()
			<-done
			t.Error("center did not shut down after closing stdin")
		}
		if waitErr != nil {
			raw, _ := os.ReadFile(logPath)
			t.Errorf("center exited with %v\n%s", waitErr, raw)
		}
	})
	t.Cleanup(f.stop)
	f.origin = leaderCatalogAcceptanceOrigin(t, logPath, done)
}

func leaderCatalogAcceptanceOrigin(t *testing.T, logPath string, done <-chan struct{}) string {
	t.Helper()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		raw, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(string(raw), "\n") {
			var entry struct{ Msg, Console string }
			if json.Unmarshal([]byte(line), &entry) == nil && entry.Msg == "center ready" && entry.Console != "" {
				return entry.Console
			}
		}
		select {
		case <-done:
			t.Fatal("center exited before readiness")
		case <-deadline.C:
			t.Fatalf("center startup timed out\n%s", raw)
		case <-tick.C:
		}
	}
}
