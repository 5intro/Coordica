package main

import (
	"os"
	"path/filepath"
	"testing"

	"coordica/internal/selfupdate"
)

func TestKeygenKeepsSeedPrivateAndNeverOverwrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture.seed")
	if err := run([]string{"keygen", "--out", path}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = selfupdate.ReadSeed(raw); err != nil {
		t.Fatal(err)
	}
	if err = run([]string{"keygen", "--out", path}); err == nil {
		t.Fatal("existing key overwritten")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(raw) {
		t.Fatal("original key changed")
	}
}
