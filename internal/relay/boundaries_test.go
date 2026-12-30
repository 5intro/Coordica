package relay

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNoOtherTenantFallbackNoUnenrolledPeer(t *testing.T) {
	f := newFixture(t)
	var hits atomic.Int32
	f.center(t, 0, func(w http.ResponseWriter, r *http.Request) { hits.Add(1) })
	// Same inner hostname and trust, but the second tenant has no Center.
	for _, i := range []int{3, 4} {
		res, err := f.runner(t, i).Get(serviceURL + "/api/v1/runner/state")
		if err == nil {
			res.Body.Close()
			t.Fatal("paired without a matching Center")
		}
	}
	if hits.Load() != 0 {
		t.Fatal("unexpected delivery")
	}
}

func TestVerifyBothTLSIdentitiesAndEnrollmentRole(t *testing.T) {
	f := newFixture(t)
	var hits atomic.Int32
	f.center(t, 0, func(w http.ResponseWriter, r *http.Request) { hits.Add(1) })
	normal := f.clients[1]
	for _, change := range []string{"no client cert", "untrusted relay", "wrong role", "untrusted Center", "wrong Center name", "changed Center leaf"} {
		t.Run(change, func(t *testing.T) {
			cfg := normal
			cfg.outer = cfg.outer.Clone()
			inner := &tls.Config{RootCAs: f.roots}
			base := serviceURL
			switch change {
			case "no client cert":
				cfg.outer.Certificates = nil
			case "untrusted relay":
				cfg.outer.RootCAs = x509.NewCertPool()
			case "wrong role":
				cfg.outer.Certificates = f.clients[0].outer.Certificates
			case "untrusted Center":
				inner.RootCAs = cfg.outer.RootCAs
			case "changed Center leaf":
				inner.VerifyConnection = func(tls.ConnectionState) error { return fmt.Errorf("different Center fingerprint") }
			case "wrong Center name":
				base = "https://other.invalid"
			}
			rt, err := cfg.RoundTripper(base, inner)
			check(t, err)
			client := http.Client{Transport: rt, Timeout: 5 * time.Second}
			res, err := client.Get(base + "/api/v1/runner/state")
			if err == nil {
				res.Body.Close()
				t.Fatal("accepted invalid identity")
			}
		})
	}
	if hits.Load() != 0 {
		t.Fatal("request crossed a TLS or enrollment boundary")
	}
}

func TestStrictConfigurationAndRestrictedSurface(t *testing.T) {
	f := newFixture(t)
	if f.clients[1].ValidateCenter() == nil {
		t.Fatal("runner configured as Center")
	}
	for _, name := range f.clients[0].PrivatePaths() {
		if !filepath.IsAbs(name) {
			t.Fatal("unanchored path")
		}
		if _, err := os.Stat(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, origin := range []string{
		"http://localhost", "https://example.invalid/path", "https://user@example.invalid",
		"https://example.invalid?", "https://example.invalid#x",
	} {
		if _, err := f.clients[1].RoundTripper(origin, &tls.Config{RootCAs: f.roots}); err == nil {
			t.Fatal("accepted non-origin")
		}
	}
	for _, setting := range []*tls.Config{nil, {}, {ServerName: "other.invalid", RootCAs: f.roots}} {
		if _, err := f.clients[1].RoundTripper(serviceURL, setting); err == nil {
			t.Fatal("accepted non-specific Center trust")
		}
	}
	rt, err := f.clients[1].RoundTripper(serviceURL, &tls.Config{RootCAs: f.roots})
	check(t, err)
	for _, dest := range []string{
		"https://other.invalid/api/v1/runner/state", serviceURL + "/api/v1/state", serviceURL + "/api/v1/runner/local-entry",
		serviceURL + "/api/v1/runner/chat-credentials", serviceURL + "/api/v1/runs/../state",
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, dest, nil)
		check(t, err)
		if _, err = rt.RoundTrip(req); err == nil || !strings.Contains(err.Error(), "outside") {
			t.Fatalf("not rejected before dial: %v", err)
		}
	}
}

func TestNoReplayOnRelayShutdown(t *testing.T) {
	f := newFixture(t)
	var hits atomic.Int32
	started := make(chan struct{})
	stopped := make(chan struct{})
	f.center(t, 0, func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) != 1 {
			t.Error("duplicate request")
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != "fixture" {
			t.Error("missing request")
		}
		close(started)
		<-r.Context().Done()
		close(stopped)
	})
	runner := f.runner(t, 1)
	result := make(chan error, 1)
	go func() {
		res, err := runner.Post(serviceURL+"/api/v1/runner/claim", "application/json", strings.NewReader("fixture"))
		if err == nil {
			res.Body.Close()
		}
		result <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("initial request not observed")
	}
	f.stop()
	if err := <-result; err == nil {
		t.Fatal("reported success without response")
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Center did not observe disconnection")
	}
	if hits.Load() != 1 {
		t.Fatal("relay replayed request")
	}
}

func TestEnrollmentAndCapacity(t *testing.T) {
	pinA, pinB := strings.Repeat("a", 64), strings.Repeat("b", 64)
	valid := tenant{"team", pinA, []string{pinB}}
	for _, entries := range [][]tenant{
		nil, {valid, valid}, {{"team", pinA, []string{pinA}}}, {{"team", pinA, nil}}, {{"team", pinA, []string{"invalid"}}},
	} {
		if _, err := enroll(entries); err == nil {
			t.Fatal("accepted ambiguous or invalid enrollment")
		}
	}
	f := newFixture(t)
	leaf := f.clients[1].outer.Certificates[0].Leaf
	key := sha256.Sum256(leaf.Raw)
	valid.Runners[0] = fmt.Sprintf("%x", key)
	members, err := enroll([]tenant{valid})
	check(t, err)
	m := members[key]
	for range 4 {
		select {
		case m.slots <- struct{}{}:
		default:
			t.Fatal("insufficient Runner capacity")
		}
	}
	req := httptest.NewRequest(http.MethodGet, route+runnerRole, nil)
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Protocol", protocol)
	req.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{leaf}}}
	rr := httptest.NewRecorder()
	broker{t.Context(), members, time.Now().Add(time.Minute)}.ServeHTTP(rr, req)
	if rr.Code != http.StatusTooManyRequests || len(m.slots) != 4 {
		t.Fatal("Runner limit must reject excess connections")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := ServeCenter(ctx, ClientConfig{}, nil, nil); err == nil {
		t.Fatal("missing credentials")
	}
}
