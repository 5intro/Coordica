package main

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"coordica/internal/agent"
	"coordica/internal/domain"
	"coordica/internal/runner"
)

func TestPairRelativeCAAcrossRunnerWorkingDirectories(t *testing.T) {
	original, other, data := t.TempDir(), t.TempDir(), t.TempDir()
	t.Chdir(original)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	seen := make(chan struct{}, 1)
	center := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/runner/register" && r.Header.Get("Authorization") != "Bearer test-node-token" {
			http.Error(w, "unexpected identity", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/api/v1/runner/register":
			_ = json.NewEncoder(w).Encode(domain.RegisterResponse{NodeID: "test-node", Token: "test-node-token"})
		case "/api/v1/runner/presence":
			_, _ = w.Write([]byte("null"))
		case "/api/v1/runner/claim":
			// A claim only follows a successful presence response.
			_, _ = w.Write([]byte("null"))
			seen <- struct{}{}
			cancel()
		default:
			http.NotFound(w, r)
		}
	}))
	defer center.Close()
	ca := "center CA.crt"
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: center.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("pair.code", []byte("sample-code"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"pair", "--center", center.URL, "--ca", ca, "--data", data, "--name", "Example", "--code-file", "pair.code"}
	for _, tool := range agent.BuiltinDefinitions() {
		args = append(args, "--tool-executable", tool.ID+"="+filepath.Join(data, "absent", tool.ID))
	}
	if err := run(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	t.Chdir(other)
	cfg, err := runner.Load(data)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(cfg.TLSCA) || cfg.NodeID != "test-node" {
		t.Fatal("relative CA or unexpected node in persisted pairing")
	}
	// The center must see the original identity over HTTPS after changing cwd.
	deadline, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	if err := run(deadline, []string{"runner", "--data", data, "--console-listen", "off"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-seen:
	default:
		t.Fatal("restarted Runner never progressed past presence")
	}
}

func TestPairCAPathKeepsSelectedFile(t *testing.T) {
	t.Chdir(t.TempDir())
	target := filepath.Join("certificates", "current")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"center.crt", filepath.Join("certificates", "center.crt")} {
		if err := os.WriteFile(name, []byte("sample"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(target, "link"); err != nil {
		t.Skipf("directory symlink unavailable: %v", err)
	}
	// Keep the literal parent segment so the OS resolves the caller's selection.
	name := "link" + string(filepath.Separator) + ".." + string(filepath.Separator) + "center.crt"
	selected, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	cleaned, err := os.Stat(filepath.Clean(name))
	if err != nil {
		t.Fatal(err)
	}
	got, err := pairingCAPath(name)
	if !os.SameFile(selected, cleaned) {
		if err == nil {
			t.Fatal("ambiguous CA file accepted")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := os.Stat(got)
	if err != nil || !os.SameFile(selected, persisted) {
		t.Fatal("anchoring substituted another CA file", err)
	}
}

func TestPairCAPaths(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	absolute := filepath.Join(root, "center.crt")
	for _, name := range []string{"", absolute} {
		got, err := pairingCAPath(name)
		if err != nil || got != name {
			t.Fatalf("pairingCAPath(%q) = %q, %v", name, got, err)
		}
	}
	if err := os.WriteFile("center.crt", []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	// Missing components must not disappear before the chosen CA is opened.
	name := "absent" + string(filepath.Separator) + ".." + string(filepath.Separator) + "center.crt"
	_, lookupErr := os.Stat(name)
	if _, err := pairingCAPath(name); (err == nil) != (lookupErr == nil) {
		t.Fatal("cleaning changed the original CA lookup", err, lookupErr)
	}
}
