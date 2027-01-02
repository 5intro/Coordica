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

func TestCodexWindowsExplicitEffortThroughSelectedShim(t *testing.T) {
	t.Setenv(windowsLeaderSandboxEnv, "elevated")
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
	registry.codexAppxQuery = func(context.Context) codexPackageObservation { return codexPackageObservation{} }
	if untrusted := registry.Probe(ctx, "codex", ""); untrusted.Available || untrusted.DiscoveryCode != "codex_source_unverified" {
		t.Fatalf("unsigned PATH shim must require explicit selection: %+v", untrusted)
	}
	cap := registry.Probe(ctx, "codex", shim)
	if !cap.Available || cap.Executable != shim {
		t.Fatalf("explicitly selected shim was not resolved: %+v", cap)
	}

	req.Executable = shim
	assertConfig := func(req Request, wantApproval, wantEffort string) []string {
		t.Helper()
		result, err := registry.Execute(ctx, req, nil)
		if err != nil || result.ExitCode != 0 || !result.TreeStopped {
			t.Fatalf("execution did not return a stopped success: %+v %v", result, err)
		}
		var args []string
		if err := json.Unmarshal([]byte(result.OutputText), &args); err != nil {
			t.Fatal(err)
		}
		configs := []string{}
		for i, arg := range args {
			if arg == "--config" && i+1 < len(args) {
				configs = append(configs, args[i+1])
			}
		}
		expectedMode := "windows.sandbox=" + codexEffortValue(req.Executable, "elevated")
		if !slices.Equal(configs, []string{expectedMode, wantApproval, wantEffort}) {
			t.Fatalf("configuration argv = %q, want explicit sandbox %q, approval %q and reasoning %q", args, expectedMode, wantApproval, wantEffort)
		}
		return args
	}
	assertConfig(req, "approval_policy='never'", "model_reasoning_effort='high'")
	native := req
	native.Executable = exe
	assertConfig(native, `approval_policy="never"`, `model_reasoning_effort="high"`)

	assertRejected := func(req Request) {
		t.Helper()
		started := false
		_, err := registry.Execute(ctx, req, func(event Event) { started = started || event.Type == "process.started" })
		if !errors.Is(err, process.ErrUnsafeBatchCommand) || started {
			t.Fatalf("unsafe batch argument must fail before execution: started=%t, err=%v", started, err)
		}
	}
	req.OutputSchemaPath = `invalid"schema.json`
	assertRejected(req)

	// The same executable passes its version probe above. The private
	// workspace parent is valid as cwd, but its absolute name is unsafe in argv.
	parent := filepath.Join(t.TempDir(), "Coordica (pilot)")
	req.WorkDir, req.Prompt = filepath.Join(parent, "workspace"), "schema args"
	if err := os.MkdirAll(req.WorkDir, 0700); err != nil {
		t.Fatal(err)
	}
	req.OutputSchemaPath = filepath.Join(parent, "execution.schema.json")
	if err := os.WriteFile(req.OutputSchemaPath, []byte(`{"type":"object"}`), 0600); err != nil {
		t.Fatal(err)
	}
	assertRejected(req)
	native = req
	native.Executable = exe
	assertConfig(native, `approval_policy="never"`, `model_reasoning_effort="high"`)

	req.OutputSchemaPath = filepath.Join("..", "execution.schema.json")
	args := assertConfig(req, "approval_policy='never'", "model_reasoning_effort='high'")
	index := slices.Index(args, "--output-schema")
	if index < 0 || index+1 == len(args) || args[index+1] != req.OutputSchemaPath {
		t.Fatalf("schema did not cross the shim argv boundary: %q", args)
	}
}
