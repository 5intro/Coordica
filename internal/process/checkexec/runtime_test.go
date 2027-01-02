package checkexec

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"coordica/internal/domain"
)

func TestExplicitRuntimeAndIndependentPreflight(t *testing.T) {
	ctx := context.Background()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := "node"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	missing := domain.Check{Name: "missing Node", Command: filepath.Join(t.TempDir(), name), Runtime: "node", TimeoutSeconds: 10}
	pass := domain.Check{Name: "unrelated", Command: binary, Args: []string{"-test.run=^TestCheckSubprocess$", "--", "pass"}, TimeoutSeconds: 10}
	results, quiet, err := RunIndependent(ctx, t.TempDir(), []domain.Check{missing, pass}, os.Environ(), true)
	if err == nil || !quiet || len(results) != 2 || results[0].Passed || results[0].Diagnostic == nil || results[0].Diagnostic.FailureKind != "check_environment" || results[0].Diagnostic.AssertionState != "not_reached" || !results[1].Passed || results[1].Diagnostic.AssertionState != "unknown" {
		t.Fatal(results, quiet, err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node runtime not installed")
	}
	check := domain.Check{Name: "real-version", Command: node, Runtime: "node", Args: []string{"--version"}, TimeoutSeconds: 10}
	results, quiet, err = RunIndependent(ctx, t.TempDir(), []domain.Check{check}, os.Environ(), false)
	if err != nil || !quiet || len(results) != 1 || !results[0].Passed || results[0].Diagnostic.RuntimeVersion == "" || results[0].Diagnostic.WorkingDirectory != "." {
		t.Fatal(results, quiet, err)
	}
	check.Args = []string{"--test", "tests/*.test.js"}
	results, quiet, err = RunIndependent(ctx, t.TempDir(), []domain.Check{check}, os.Environ(), false)
	if err == nil || !quiet || len(results) != 1 || results[0].Diagnostic.Stage != "inputs" || results[0].Diagnostic.AssertionState != "not_reached" {
		t.Fatal("glob not fenced", results, quiet, err)
	}
	old, quiet, err := Run(ctx, t.TempDir(), []domain.Check{pass}, os.Environ())
	if err != nil || !quiet || old[0].Diagnostic != nil {
		t.Fatal("legacy wire changed", old, err)
	}
}
