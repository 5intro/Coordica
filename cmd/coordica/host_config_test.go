package main

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/centerhost"
)

func TestHostConfigCommandRetriesPreserveSavedConfig(t *testing.T) {
	for _, name := range []string{"default Leader", "explicit Leader executable"} {
		t.Run(name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, "config", "center.json")
			args := []string{
				"host-config", "--host-role", "center", "--path", path,
				"--data", filepath.Join(root, "data"), "--chat-profile", filepath.Join(root, "chat.json"),
				"--repository", filepath.Join(root, "repo"), "--binary", filepath.Join(root, "coordica"),
				"--runtime-path", root, "--branch", "feature/config",
			}
			var overrides map[string]string
			if name == "explicit Leader executable" {
				executable := filepath.Join(root, "codex")
				overrides = map[string]string{"codex": executable}
				args = append(args, "--leader-tool-executable", "codex="+executable)
			}
			save := func(projectName string) error {
				return run(t.Context(), append(args, "--name", projectName))
			}
			if err := save("Fixture"); err != nil {
				t.Fatal("initial save:", err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := save("Fixture"); err != nil {
				t.Fatal("identical CLI retry:", err)
			}
			if err := save("Changed fixture"); err == nil || !strings.Contains(err.Error(), "conflicts") {
				t.Fatal("changed CLI config should conflict:", err)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("saved file changed after retry or conflict:", err)
			}
			config, err := centerhost.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if config.Name != "Fixture" || config.Branch != "feature/config" || !maps.Equal(config.LeaderExecutables, overrides) {
				t.Fatalf("unexpected saved project, branch or Leader overrides: %q, %q, %v", config.Name, config.Branch, config.LeaderExecutables)
			}
		})
	}
}
