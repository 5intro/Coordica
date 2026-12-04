package runtimedsh

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"coordica/internal/runtime"
)

func controlledConfig(t *testing.T) (runtime.BindingConfig, LocalConfig) {
	t.Helper()
	root := t.TempDir()
	work, state, exe := filepath.Join(root, "work"), filepath.Join(root, "state"), filepath.Join(root, "dsh")
	for _, directory := range []string{work, state} {
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return runtime.BindingConfig{
		Target:          runtime.Target{Harness: "dsh", Model: "deepseek-v4-flash"},
		ProtocolVersion: "acp-v1", ApprovalPolicy: "deny", Sandbox: "external",
	}, LocalConfig{Executable: exe, Workspace: work, StateRoot: state, LoopbackURL: "http://127.0.0.1:8642/v1"}
}

func TestControlledScopeReopensAndFencesReplacement(t *testing.T) {
	config, native := controlledConfig(t)
	before, err := New(t.Context(), config, native)
	if err != nil {
		t.Fatal(err)
	}
	bound := before.Config()
	if bound.ResumeScope.StorageID == "" || bound.ResumeScope.AuthorityID == "" || bound.WorkspaceFingerprint == "" {
		t.Fatal("missing measured scope")
	}
	after, err := New(t.Context(), bound, native)
	if err != nil || after.Config() != bound {
		t.Fatalf("reopen changed measured scope: %v", err)
	}
	other := native
	other.LoopbackURL = "http://127.0.0.1:8643/v1"
	if _, err := New(t.Context(), bound, other); !errors.Is(err, runtime.ErrConflict) {
		t.Fatalf("an existing binding accepted a changed endpoint: %v", err)
	}
	other = native
	other.Workspace = t.TempDir()
	otherPort, err := New(t.Context(), config, other)
	if err != nil {
		t.Fatal(err)
	}
	otherConfig := otherPort.Config()
	if otherConfig.ResumeScope.StorageID != bound.ResumeScope.StorageID ||
		otherConfig.ResumeScope.AuthorityID == bound.ResumeScope.AuthorityID || otherConfig.WorkspaceFingerprint == bound.WorkspaceFingerprint {
		t.Fatal("a new workspace should share the native store's uniqueness scope, with its own resume authority")
	}
	if _, err := New(t.Context(), bound, other); !errors.Is(err, runtime.ErrConflict) {
		t.Fatalf("an existing binding accepted a changed workspace: %v", err)
	}
	sessions := filepath.Join(native.StateRoot, "sessions")
	if err := os.Rename(sessions, sessions+"-saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sessions, 0700); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(before.native.verify(), runtime.ErrConflict) {
		t.Fatal("an existing port accepted a replaced session directory")
	}
	if _, err := New(t.Context(), bound, native); !errors.Is(err, runtime.ErrConflict) {
		t.Fatalf("an existing binding accepted a replaced session directory: %v", err)
	}
}

func TestControlledScopeRejectsDotEnvAndNonliteralEndpoint(t *testing.T) {
	config, native := controlledConfig(t)
	for _, address := range []string{
		"https://127.0.0.1:8642/v1", "http://localhost:8642/v1", "http://127.0.0.1:8642/v1?",
		"http://user@127.0.0.1:8642/v1", "http://127.0.0.1:0/v1", "http://127.0.0.1:8642/v1/",
	} {
		invalid := native
		invalid.LoopbackURL = address
		if _, err := New(t.Context(), config, invalid); !errors.Is(err, runtime.ErrInvalid) {
			t.Fatalf("accepted endpoint %q: %v", address, err)
		}
	}
	if err := os.Symlink("absent", filepath.Join(native.Workspace, ".env")); err != nil {
		t.Fatal(err)
	}
	if _, err := New(t.Context(), config, native); !errors.Is(err, runtime.ErrInvalid) {
		t.Fatalf("accepted a workspace environment file: %v", err)
	}
}

func TestControlledStopFencesOwnerGenerationAndCorrelatedProof(t *testing.T) {
	config, native := controlledConfig(t)
	port, err := New(t.Context(), config, native)
	if err != nil {
		t.Fatal(err)
	}
	call := runtime.NativeCreate{BindingID: "binding", CommandID: "create", OwnerID: "owner", Generation: 1,
		TaskID: "task", RunID: "run", RunGeneration: 1, Config: port.Config()}
	id := runtime.NativeSessionID{Harness: "dsh", Value: "native"}
	port.slot = &bindingSlot{call: call, observed: id, ready: true, treeStopped: true}
	release := call
	release.CommandID = "release"
	stale := release
	stale.Generation++
	if proof, err := port.Stop(t.Context(), stale, id); proof != (runtime.BindingStop{}) || err == nil {
		t.Fatal("stale generation received a stop proof")
	}
	stale = release
	stale.OwnerID = "other-owner"
	if proof, err := port.Stop(t.Context(), stale, id); proof != (runtime.BindingStop{}) || err == nil {
		t.Fatal("another owner received a stop proof")
	}
	proof, err := port.Stop(t.Context(), release, id)
	if !errors.Is(err, runtime.ErrStopUnconfirmed) || !proof.TreeStopped || proof.SessionClosed || proof.NativeID != id {
		t.Fatalf("fallback gave inaccurate release evidence: %+v, %v", proof, err)
	}
	if replay, err := port.Stop(t.Context(), release, id); replay != proof || !errors.Is(err, runtime.ErrStopUnconfirmed) {
		t.Fatal("same release command lost its stop evidence")
	}
	if proof, err := port.Stop(t.Context(), call, id); proof != (runtime.BindingStop{}) || err == nil {
		t.Fatal("another command received the release's cached proof")
	}
}
