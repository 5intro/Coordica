package selfupdate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestUpdateConsoleRefusesUntrustedDownloads(t *testing.T) {
	raw, public, manifest, build, now := fixture(t)
	for _, tc := range []struct {
		name, failure string
		download      bool
	}{
		{"untrusted TLS", "tls", false},
		{"wrong publisher", "signature", false},
		{"damaged artifact", "release_unavailable", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var downloads, activations atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/" + Repository + "/releases/latest/download/" + manifestName:
					_, _ = w.Write(raw)
				case "/" + Repository + "/releases/download/" + manifest.Tag + "/" + manifest.Artifacts[0].Name:
					downloads.Add(1)
					_, _ = w.Write([]byte("fixtur!"))
				default:
					t.Error("unexpected release request", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			roots := x509.NewCertPool()
			if tc.failure != "tls" {
				roots.AddCert(server.Certificate())
			}
			client := Client()
			client.Transport = &http.Transport{
				TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "127.0.0.1", MinVersion: tls.VersionTLS13},
				DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
					if address != "github.com:443" {
						return nil, errors.New("unexpected release host")
					}
					return new(net.Dialer).DialContext(ctx, network, server.Listener.Addr().String())
				},
			}
			defer client.CloseIdleConnections()
			key := public
			if tc.failure == "signature" {
				key = ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)).Public().(ed25519.PublicKey)
			}
			dir := t.TempDir()
			m := newManager(t.Context(), client, key, build, "v1", dir, func() time.Time { return now })
			m.EnableActivation(func(string, []byte, string) error { activations.Add(1); return nil })
			s := consoleStatus(t, m, "/check", "")
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
				s = consoleStatus(t, m, "", "")
				if s.State == "available" && tc.download && downloads.Load() == 0 {
					s = consoleStatus(t, m, "/stage", s.Offer.ID)
				}
				if s.State != "checking" && s.State != "staging" {
					break
				}
				time.Sleep(time.Millisecond * 10)
			}
			if s.State != "unavailable" || s.FailureCode != tc.failure || s.RestartConfirmed || s.Offer != nil || s.StagedOffer != nil ||
				strings.Contains(s.Message, server.Listener.Addr().String()) {
				t.Fatalf("unexpected console response %+v", s)
			}
			files, err := os.ReadDir(dir)
			if err != nil || len(files) != 0 || activations.Load() != 0 || downloads.Load() > 1 || (downloads.Load() == 1) != tc.download {
				t.Fatalf("unsafe update: files %d, downloads %d, activations %d, error %v", len(files), downloads.Load(), activations.Load(), err)
			}
		})
	}
}

func consoleStatus(t *testing.T, m *Manager, action, id string) Status {
	t.Helper()
	method := http.MethodGet
	if action != "" {
		method = http.MethodPost
	}
	raw, _ := json.Marshal(map[string]string{"offer_id": id})
	req := httptest.NewRequest(method, "/api/v1/local/update"+action, bytes.NewReader(raw))
	req.Header.Set("X-Coordica-Local", "1")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	m.HTTP(w, req)
	var s Status
	if (w.Code != 200 && w.Code != 202) || json.Unmarshal(w.Body.Bytes(), &s) != nil {
		t.Fatalf("unexpected update reply %d", w.Code)
	}
	return s
}
