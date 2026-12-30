package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"coordica/internal/relay"
)

func TestSetupCommand(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "server")
	call := func(args ...string) error {
		return run(t.Context(), append(args, "--data", dir))
	}
	if call("init") == nil || call("init", "--host", "https://example.org/path") == nil {
		t.Fatal("invalid setup unexpectedly succeeded")
	}
	if err := call("init", "--host", "relay.example.org"); err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	original := read("server.json")
	if call("init", "--host", "other.example.org") == nil || !bytes.Equal(original, read("server.json")) {
		t.Fatal("existing setup was not preserved")
	}
	for _, name := range []string{"center.json", "runner.json"} {
		cfg, err := relay.LoadClient(filepath.Join(dir, name))
		if err != nil || (cfg.ValidateCenter() == nil) != (name == "center.json") {
			t.Fatalf("unexpected role or invalid file %q: %v", name, err)
		}
	}
	if err := call("add-runner"); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "runner-*.json"))
	if err != nil || len(files) != 1 || bytes.Equal(original, read("server.json")) {
		t.Fatal("no distinct enrollment added")
	}
	if err := run(t.Context(), []string{"--config", files[0]}); err == nil {
		t.Fatal("client file accepted in place of server config")
	}
}
