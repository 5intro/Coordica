package main

import (
	"path/filepath"
	"testing"
)

func TestMaintenanceRequiresAbsoluteOriginalFileBackedFlags(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "file")
	for _, name := range []string{"relay-config", "tls-cert", "tls-key", "git-auth-file", "github-token-file", "leader-tools-file", "leader-executable", "leader-tool-executable"} {
		prefix := ""
		if name == "leader-tool-executable" {
			prefix = "codex="
		}
		for _, args := range [][]string{{"--" + name, prefix + "relative.file"}, {"--" + name + "=" + prefix + "relative.file"}, {"-" + name, prefix + "relative.file"}, {"--" + name, prefix + "relative.file", "--" + name, prefix + abs}} {
			if e := validateMaintenanceFileArguments(args); e == nil {
				t.Fatalf("accepted relative original %s", name)
			}
		}
		if e := validateMaintenanceFileArguments([]string{"--" + name, prefix + abs}); e != nil {
			t.Fatalf("absolute original %s: %v", name, e)
		}
	}
	if e := validateMaintenanceFileArguments([]string{"--listen", "127.0.0.1:8080", "--local-development=false"}); e != nil {
		t.Fatal(e)
	}
}
