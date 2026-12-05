package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"coordica/internal/process"
)

func TestCodexWindowsExplicitEffortThroughPATHShim(t *testing.T) {
	req := fixtureRequest(t, "codex", "args")
	req.Model, req.ReasoningEffort = "gpt-6.1-sol", "high"
	exe := req.Executable
	shim := filepath.Join(t.TempDir(), "npm tools", "codex.cmd")
	if strings.ContainsAny(exe+shim, `"%!^&|<>()`) {
		t.Fatal("test Runner paths are outside restricted Windows shim support")
	}
	if err := os.MkdirAll(filepath.Dir(shim), 0700); err != nil {
		t.Fatal(err)
	}
	// Forward %* like npm, using the existing local protocol fixture as the
	// native child for version, model discovery, and execution.
	body := "@echo off\r\n" + `"` + exe + `" %*` + "\r\nexit /b %errorlevel%\r\n"
	if err := os.WriteFile(shim, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(shim))
	t.Setenv("PATHEXT", ".COM;.EXE;.BAT;.CMD")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	registry := DefaultRegistry()
	cap := registry.Probe(ctx, "codex", "")
	if !cap.Available || cap.Executable != shim {
		t.Fatalf("PATH version probe did not resolve the installed shim: %+v", cap)
	}

	req.Executable = ""
	assertConfig := func(req Request, want string) {
		t.Helper()
		result, err := registry.Execute(ctx, req, nil)
		if err != nil || result.ExitCode != 0 || !result.TreeStopped {
			t.Fatalf("execution did not return a stopped success: %+v %v", result, err)
		}
		var args []string
		if err := json.Unmarshal([]byte(result.OutputText), &args); err != nil {
			t.Fatal(err)
		}
		index := slices.Index(args, "--config")
		if index < 0 || index+1 == len(args) || args[index+1] != want || slices.Contains(args[index+2:], "--config") {
			t.Fatalf("configuration argv = %q, want one --config followed by %q", args, want)
		}
	}
	assertConfig(req, "model_reasoning_effort='high'")
	native := req
	native.Executable = exe
	assertConfig(native, `model_reasoning_effort="high"`)

	req.OutputSchemaPath = `invalid"schema.json`
	started := false
	_, err := registry.Execute(ctx, req, func(event Event) { started = started || event.Type == "process.started" })
	if !errors.Is(err, process.ErrUnsafeBatchCommand) || started {
		t.Fatalf("quoted batch argument must fail before execution: started=%t, err=%v", started, err)
	}
}
