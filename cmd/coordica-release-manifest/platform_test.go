package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSignRejectsExplicitUnknownOrEmptyPlatformBeforeReadingKey(t *testing.T) {
	for _, p := range []string{"", "linux-amd64", "darwin-arm64", "windows-arm64"} {
		err := run([]string{"sign", "--artifacts", t.TempDir(), "--seed-file", filepath.Join(t.TempDir(), "absent"), "--tag", "v0.2.7", "--commit", strings.Repeat("a", 40), "--platform", p})
		if err == nil || !strings.Contains(err.Error(), "--platform must be windows-amd64") {
			t.Fatalf("invalid platform %q: %v", p, err)
		}
	}
}
