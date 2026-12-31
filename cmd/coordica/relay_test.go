package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"coordica/internal/agent"
	"coordica/internal/apiclient"
	"coordica/internal/domain"
	"coordica/internal/relay"
	"coordica/internal/runner"
)

func TestRelayCLIRejectsAmbiguousOrIncompleteRouteBeforeBootstrap(t *testing.T) {
	data := filepath.Join(t.TempDir(), "new")
	for _, args := range [][]string{
		{"serve", "--relay-config="},
		{"serve", "--relay-config", "missing", "--listen", "127.0.0.1:0"},
		{"serve", "--relay-config", "missing", "--console-listen", "0.0.0.0:0"},
		{"serve", "--relay-config", "missing", "--runner-url", "http://127.0.0.1:8080"},
		{"pair", "--relay-config="},
		{"pair", "--relay-config", "missing"},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := run(ctx, append(args, "--data", data))
		if err == nil {
			t.Fatalf("accepted %v", args)
		}
		if _, err := os.Stat(data); !os.IsNotExist(err) {
			t.Fatalf("%v touched state before checking route", args)
		}
	}
}

func relayProcess(t *testing.T, serve func(context.Context) error) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- serve(ctx) }()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(12 * time.Second):
				t.Error("relay test process failed to stop")
			}
		})
	}
	t.Cleanup(stop)
	return stop
}

func waitLocalJSON(t *testing.T, addr, path string, out any) {
	t.Helper()
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); {
		res, err := client.Get("http://" + addr + path)
		if err == nil {
			err = json.NewDecoder(res.Body).Decode(out)
			res.Body.Close()
			if res.StatusCode == http.StatusOK && err == nil {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("local %s not ready", path)
}

func TestRelayCLIPairAndReopenThroughLocalConsole(t *testing.T) {
	t.Run("invitation", func(t *testing.T) { relayPairAndReopen(t, true) })
	t.Run("explicit", func(t *testing.T) { relayPairAndReopen(t, false) })
}

func relayPairAndReopen(t *testing.T, automatic bool) {
	root := t.TempDir()
	t.Chdir(root)
	relayAddr := netip.MustParseAddrPort(freeAddress(t))
	if err := relay.Initialize("relay", relayAddr.Addr().String(), int(relayAddr.Port())); err != nil {
		t.Fatal(err)
	}
	relayProcess(t, func(ctx context.Context) error {
		return relay.ListenAndServe(ctx, filepath.Join(root, "relay", "server.json"))
	})
	// Wait for the listener before starting either side. Do not retry a
	// registration when the service start and test goroutines race.
	for deadline := time.Now().Add(10 * time.Second); ; {
		conn, err := net.DialTimeout("tcp", relayAddr.String(), time.Second)
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("local relay did not start")
		}
		time.Sleep(50 * time.Millisecond)
	}
	console := freeAddress(t)
	for console == relayAddr.String() {
		console = freeAddress(t)
	}
	data := filepath.Join(root, "main")
	args := []string{"--relay-config", filepath.Join(root, "relay", "center.json"), "--console-listen", console, "--data", data}
	origin := "https://center.coordica.invalid"
	if !automatic {
		if err := certificate([]string{"--out", "inner", "--hosts", "center.invalid"}); err != nil {
			t.Fatal(err)
		}
		origin = "https://center.invalid"
		args = append(args, "--runner-url", origin, "--tls-cert", filepath.Join(root, "inner", "center.crt"), "--tls-key", filepath.Join(root, "inner", "center.key"))
	}
	stopCenter := relayProcess(t, func(ctx context.Context) error { return serve(ctx, args) })
	var local domain.LocalInfo
	waitLocalJSON(t, console, "/api/v1/local/info", &local)
	raw, err := os.ReadFile(filepath.Join(data, "owner.token"))
	if err != nil {
		t.Fatal(err)
	}
	owner, err := apiclient.New("http://"+console, string(raw), "")
	if err != nil {
		t.Fatal(err)
	}
	defer owner.CloseIdleConnections()
	meta, err := owner.Do(t.Context(), "GET", "/api/v1/system/connection", "", nil)
	var info domain.ConnectionInfo
	if err != nil || json.Unmarshal(meta, &info) != nil || info.RunnerTransport != "relay" || info.RunnerListen != "" ||
		info.RunnerURL != origin || info.CertificateSHA256 == "" || strings.Contains(string(meta), "wss:") {
		t.Fatal("invalid relay connection metadata", err)
	}
	raw, err = owner.Do(t.Context(), "POST", "/api/v1/pairings", "test-pair", map[string]string{"name": "Relay test"})
	var receipt struct {
		Code      string    `json:"code"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err != nil || json.Unmarshal(raw, &receipt) != nil || receipt.Code == "" {
		t.Fatal("could not issue pairing", err)
	}
	invite := relayInvitation{Version: version, Transport: "relay", CenterURL: origin, CertificatePEM: info.CertificatePEM,
		CertificateSHA: info.CertificateSHA256, Code: receipt.Code, ExpiresAt: receipt.ExpiresAt, Name: "Relay test"}
	cfg, viewer, stopRunner := runRelayPairing(t, root, invite, automatic)
	// Runner may remain up, or be manually started before the Center.
	// Reuse the registration and certificate without another invitation.
	stopCenter()
	if automatic {
		stopRunner()
		relayProcess(t, func(ctx context.Context) error {
			return runRunner(ctx, []string{"--data", filepath.Join(root, "node"), "--console-listen", viewer})
		})
		waitLocalJSON(t, viewer, "/api/v1/local/info", &local)
	}
	if _, err := owner.Do(t.Context(), "GET", "/api/v1/system/connection", "", nil); err == nil {
		t.Fatal("stopped Center unexpectedly available")
	}
	// Restore the initial directory: explicit certificate paths are absolute,
	// but the original command's relay registration and data stay unchanged.
	t.Chdir(root)
	relayProcess(t, func(ctx context.Context) error { return serve(ctx, args) })
	var reconnect domain.NodeSnapshot
	waitLocalJSON(t, viewer, "/api/v1/local/state", &reconnect)
	if reconnect.Node.ID != cfg.NodeID {
		t.Fatal("reopened Center changed node registration")
	}
	meta, err = owner.Do(t.Context(), "GET", "/api/v1/system/connection", "", nil)
	var restored domain.ConnectionInfo
	if err != nil || json.Unmarshal(meta, &restored) != nil || restored.CertificateSHA256 != info.CertificateSHA256 {
		t.Fatal("reopened Center changed certificate identity", err)
	}
}

func runRelayPairing(t *testing.T, root string, invite relayInvitation, automatic bool) (runner.Config, string, func()) {
	t.Helper()
	dir := filepath.Join(root, "node")
	args := []string{"pair", "--relay-config", filepath.Join("relay", "runner.json"), "--data", dir}
	for _, tool := range agent.BuiltinDefinitions() {
		args = append(args, "--tool-executable", tool.ID+"="+filepath.Join(root, "absent", tool.ID))
	}
	if automatic {
		args = append(args, "--invite-file", "invite.json")
		checkRelayInvitation(t, args, invite)
		// The outer identity and the local registration are both named
		// runner.json by default. Never overwrite one with the other.
		if err := run(t.Context(), append(args, "--data", filepath.Join(root, "relay"))); err == nil {
			t.Fatal("accepted an enrollment file as the registration target")
		}
		if _, err := relay.LoadClient(filepath.Join(root, "relay", "runner.json")); err != nil {
			t.Fatal("modified the enrollment file")
		}
	} else {
		if err := os.WriteFile("pair.code", []byte(invite.Code), 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, "--center", invite.CenterURL, "--name", invite.Name, "--code-file", "pair.code")
		if err := certificate([]string{"--out", "wrong", "--hosts", "center.invalid"}); err != nil {
			t.Fatal(err)
		}
		if err := run(t.Context(), append(args, "--ca", filepath.Join("wrong", "center.crt"))); err == nil {
			t.Fatal("untrusted Center certificate accepted")
		}
		args = append(args, "--ca", filepath.Join("inner", "center.crt"))
	}
	if _, err := os.Stat(filepath.Join(dir, "runner.json")); !os.IsNotExist(err) {
		t.Fatal("failed pairing saved node credentials")
	}
	if err := run(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), args); err == nil {
		t.Fatal("overwrote an existing registration")
	}
	if automatic {
		if err := os.Remove("invite.json"); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(t.TempDir())
	cfg, err := runner.Load(dir)
	if err != nil || cfg.Relay == nil || cfg.Relay.CenterURL != invite.CenterURL || cfg.CenterURL != "" ||
		!filepath.IsAbs(cfg.Relay.ConfigFile) || cfg.NodeID == "" || cfg.Name != invite.Name ||
		automatic && (cfg.TLSCA != "" || cfg.Relay.CertificatePEM != invite.CertificatePEM) ||
		!automatic && !filepath.IsAbs(cfg.TLSCA) {
		t.Fatal("relay-only registration not preserved", err)
	}
	registration, err := os.ReadFile(filepath.Join(dir, "runner.json"))
	if err != nil || strings.Contains(string(registration), invite.Code) || strings.Contains(string(registration), "PRIVATE KEY") {
		t.Fatal("unexpected pairing material in the registration")
	}
	viewer := freeAddress(t)
	stopRunner := relayProcess(t, func(ctx context.Context) error {
		return runRunner(ctx, []string{"--data", dir, "--console-listen", viewer})
	})
	var local domain.LocalInfo
	waitLocalJSON(t, viewer, "/api/v1/local/info", &local)
	if local.Mode != "runner" || local.CenterConsoleURL != "" {
		t.Fatal("relay exposed a local Center shortcut")
	}
	var snapshot domain.NodeSnapshot
	waitLocalJSON(t, viewer, "/api/v1/local/state", &snapshot)
	if snapshot.Node.ID != cfg.NodeID {
		t.Fatal("wrong paired node")
	}
	cfg.CenterURL = invite.CenterURL
	if _, err := runner.New(cfg); err == nil {
		t.Fatal("ambiguous registration accepted")
	}
	cfg.CenterURL = ""
	cfg.Relay.ConfigFile = filepath.Join(root, "missing.json")
	if _, err := cfg.NodeAPI(); err == nil {
		t.Fatal("console ignored missing relay configuration")
	}
	if _, err := runner.New(cfg); err == nil {
		t.Fatal("Runner ignored missing relay configuration")
	}
	cfg, err = runner.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, viewer, stopRunner
}

func checkRelayInvitation(t *testing.T, args []string, invite relayInvitation) {
	t.Helper()
	write := func(i relayInvitation) {
		t.Helper()
		raw, err := json.Marshal(i)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile("invite.json", raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, change := range []func(*relayInvitation){
		func(i *relayInvitation) { i.CertificateSHA = strings.Repeat("0", 64) },
		func(i *relayInvitation) { i.CenterURL = "https://different.invalid" },
		func(i *relayInvitation) { i.ExpiresAt = time.Now().Add(-time.Minute) },
		func(i *relayInvitation) { i.Transport = "direct" },
	} {
		invalid := invite
		change(&invalid)
		write(invalid)
		if err := run(t.Context(), args); err == nil {
			t.Fatal("invalid invitation accepted")
		}
	}
	write(invite)
	if err := run(t.Context(), append(args, "--name", "override")); err == nil {
		t.Fatal("overrode an invitation")
	}
}

func TestRelayCLIKeepAutomaticCenterIdentity(t *testing.T) {
	data := t.TempDir()
	dir := filepath.Join(data, "relay-tls")
	route := centerRoute{autoTLS: true, cert: filepath.Join(dir, "center.crt"), key: filepath.Join(dir, "center.key")}
	if err := route.loadTLS(data); err != nil {
		t.Fatal(err)
	}
	leaf := string(route.pair.Certificate[0])
	if err := os.WriteFile(filepath.Join(data, "coordica.db"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := route.loadTLS(data); err != nil || string(route.pair.Certificate[0]) != leaf {
		t.Fatal("Center certificate changed on restart", err)
	}
	if err := os.Rename(dir, dir+"-offline"); err != nil {
		t.Fatal(err)
	}
	if err := route.loadTLS(data); err == nil {
		t.Fatal("replaced a missing Center certificate")
	}
}

func TestRelayCLIRejectsOutOfDateInnerIdentityLocally(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "relay")
	if err := relay.Initialize(dir, "127.0.0.1", 9443); err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(root, "inner")
	if err := certificate([]string{"--out", inner, "--hosts", "center.invalid"}); err != nil {
		t.Fatal(err)
	}
	cert, key := filepath.Join(inner, "center.crt"), filepath.Join(inner, "center.key")
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	const origin = "https://center.invalid"
	now := time.Now()
	for _, tc := range []struct {
		message    string
		start, end time.Time
	}{
		{"not yet valid", now.Add(time.Hour), now.Add(2 * time.Hour)},
		{"expired", now.Add(-2 * time.Hour), now.Add(-time.Hour)},
	} {
		t.Run(tc.message, func(t *testing.T) {
			leaf.NotBefore, leaf.NotAfter = tc.start, tc.end
			der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, leaf.PublicKey, pair.PrivateKey)
			if err != nil {
				t.Fatal(err)
			}
			raw := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
			if err := os.WriteFile(cert, raw, 0600); err != nil {
				t.Fatal(err)
			}
			direct := centerRoute{cert: cert, key: key}
			if err := direct.loadTLS(root); err != nil {
				t.Fatal("changed direct certificate loading", err)
			}
			data := filepath.Join(t.TempDir(), "new")
			ctx, cancel := context.WithCancel(t.Context())
			cancel() // Even a regression cannot start workers or contact a relay.
			err = serve(ctx, []string{"--data", data, "--relay-config", filepath.Join(dir, "center.json"),
				"--tls-cert", cert, "--tls-key", key, "--runner-url", origin})
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Errorf("Center did not report invalid inner certificate: %v", err)
			}
			if _, err := os.Stat(filepath.Join(data, "coordica.db")); !os.IsNotExist(err) {
				t.Error("Center opened its database before checking the inner certificate")
			}
			_, _, err = apiclient.NewRelayedRunner(origin, "", filepath.Join(dir, "runner.json"), raw, true)
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Errorf("Runner did not report invalid pinned certificate: %v", err)
			}
		})
	}
}
