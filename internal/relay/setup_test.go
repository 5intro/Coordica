package relay

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"coordica/internal/localfile"
)

func TestSingleFileEnrollmentRealTLS(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private setup")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	check(t, Initialize(dir, "127.0.0.1", ln.Addr().(*net.TCPAddr).Port))
	if Initialize(dir, "127.0.0.1", 9443) == nil {
		t.Fatal("overwrote existing setup")
	}
	extra, err := AddRunner(dir)
	check(t, err)
	var srv serverFile
	server, err := readConfig(filepath.Join(dir, "server.json"), &srv)
	check(t, err)
	roots, leaf, err := srv.identity(server, "", "", "", x509.ExtKeyUsageServerAuth)
	check(t, err)
	members, err := enroll(srv.Tenants)
	check(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, roots, leaf, members) }()
	t.Cleanup(func() { cancel(); check(t, <-done) })
	inner := issue(t, "inner", 0, nil)
	f := fixture{inner: issue(t, "center.invalid", x509.ExtKeyUsageServerAuth, &inner), roots: trust(inner)}
	secrets := map[string]bool{srv.Secret: true}
	for _, name := range []string{"center.json", "runner.json", extra} {
		file := filepath.Join(dir, name)
		check(t, localfile.CheckPrivate(file))
		var v clientFile
		_, err := readConfig(file, &v)
		check(t, err)
		if secrets[v.Secret] || v.Roots != srv.Leaf || len(v.Secret) == 0 ||
			strings.Count(v.Secret, "PRIVATE KEY-----") != 2 {
			t.Fatal("expected individual relay credentials")
		}
		secrets[v.Secret] = true
		cfg, err := LoadClient(file)
		check(t, err)
		if len(cfg.PrivatePaths()) != 1 || cfg.PrivatePaths()[0] != file {
			t.Fatal("expected only the single access file")
		}
		f.clients = append(f.clients, cfg)
	}
	served := make(chan bool, 2)
	f.center(t, 0, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(body, []byte("one time code")) || r.URL.Path != "/api/v1/runner/register" {
			t.Error("wrong request")
		}
		served <- true
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, "paired")
	})
	for _, index := range []int{1, 2} {
		response, err := f.runner(t, index).Post(serviceURL+"/api/v1/runner/register", "application/json", strings.NewReader("one time code"))
		check(t, err)
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		check(t, err)
		if response.StatusCode != http.StatusCreated || string(body) != "paired" {
			t.Fatal("missing response")
		}
	}
	if len(served) != 2 {
		t.Fatal("expected two distinct registrations")
	}
}

func TestSingleFileEnrollmentBoundaries(t *testing.T) {
	for _, host := range []string{"", "0.0.0.0", "::", "example:9443", "https://example", "example/path", "*.example", "user@example"} {
		if _, err := setupAddress(host, 9443); err == nil {
			t.Errorf("accepted host %q", host)
		}
	}
	dir := filepath.Join(t.TempDir(), "access")
	check(t, Initialize(dir, "relay.example", 9443))
	runner := filepath.Join(dir, "runner.json")
	cfg, err := LoadClient(runner)
	check(t, err)
	if cfg.endpoint != "wss://relay.example:9443/v1/coordica/runner" ||
		time.Until(cfg.outer.Certificates[0].Leaf.NotAfter) > 367*24*time.Hour {
		t.Fatal("incorrect relay enrollment")
	}
	var v clientFile
	_, err = readConfig(runner, &v)
	check(t, err)
	v.Key = "external.key"
	check(t, writeConfig(runner, v))
	if _, err := LoadClient(runner); err == nil {
		t.Fatal("accepted mixed path/embedded key")
	}
	if err := os.Remove(runner); err != nil {
		t.Fatal(err)
	}
	if _, err := AddRunner(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(runner); !os.IsNotExist(err) {
		t.Fatal("regenerated original Runner file")
	}
}

func TestAddRunnerKeepsOnlyEnrolledQuickSetupLeaves(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "quick")
	check(t, Initialize(dir, "relay.example", 9443))
	server := filepath.Join(dir, "server.json")
	var initial serverFile
	_, err := readConfig(server, &initial)
	check(t, err)
	for range 3 {
		name, err := AddRunner(dir)
		check(t, err)
		var current serverFile
		_, err = readConfig(server, &current)
		check(t, err)
		var added clientFile
		_, err = readConfig(filepath.Join(dir, name), &added)
		check(t, err)
		if current.Roots != initial.Roots+added.Leaf || current.Tenants[0].Center != initial.Tenants[0].Center ||
			len(current.Tenants[0].Runners) != 2 || current.Tenants[0].Runners[0] != initial.Tenants[0].Runners[0] {
			t.Fatal("active identities changed or revoked certificate retained")
		}
		// A local revocation removes the fingerprint, not the old public PEM.
		current.Tenants[0].Runners = current.Tenants[0].Runners[:1]
		check(t, writeConfig(server, current))
	}
}

func TestAddRunnerNeverPrunesManualOrIncompleteTrust(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "custom")
	check(t, Initialize(dir, "relay.example", 9443))
	server := filepath.Join(dir, "server.json")
	var s serverFile
	_, err := readConfig(server, &s)
	check(t, err)
	var center clientFile
	_, err = readConfig(filepath.Join(dir, "center.json"), &center)
	check(t, err)
	ca := issue(t, "manual", 0, nil)
	manual := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Leaf.Raw}))
	for _, roots := range []string{s.Roots + manual, center.Leaf, s.Roots + "unexpected text"} {
		s.Roots = roots
		check(t, writeConfig(server, s))
		before, err := os.ReadFile(server)
		check(t, err)
		if _, err = AddRunner(dir); err == nil {
			t.Fatal("modified unrecognized trust material")
		}
		after, err := os.ReadFile(server)
		check(t, err)
		files, err := filepath.Glob(filepath.Join(dir, "runner-*.json"))
		check(t, err)
		if !bytes.Equal(before, after) || len(files) > 0 {
			t.Fatal("failed issuance changed enrollment or left an unusable access file")
		}
	}
}
