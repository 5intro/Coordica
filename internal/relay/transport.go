package relay

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// The relay has no HTTP forwarding table. Each outer pair carries one
// independently authenticated HTTPS request to the Center's Runner handler.
func (cfg ClientConfig) connect(ctx context.Context) (*websocket.Conn, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: cfg.outer.Clone(), TLSHandshakeTimeout: 8 * time.Second,
			DisableKeepAlives: true, MaxResponseHeaderBytes: 16 << 10,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	ws, res, err := websocket.Dial(ctx, cfg.endpoint, &websocket.DialOptions{
		HTTPClient: client, Subprotocols: []string{protocol},
	})
	if err != nil {
		if cfg.role == centerRole && res != nil && res.StatusCode == http.StatusRequestTimeout && time.Since(start) >= 15*time.Second {
			return nil, errIdle
		}
		return nil, errors.New("relay unavailable or peer not connected")
	}
	if ws.Subprotocol() != protocol {
		ws.CloseNow()
		return nil, errors.New("incorrect relay protocol")
	}
	return ws, nil
}

func innerConn(ctx context.Context, ws *websocket.Conn) net.Conn {
	c := websocket.NetConn(ctx, ws, websocket.MessageBinary)
	// NetConn disables coder's read limit. Reinstate it before the first read.
	ws.SetReadLimit(maxFrame)
	return c
}

// Restrict both ends. RunnerHandler still enforces individual Run operations,
// bearer scope and pairing. Center shortcuts and chat credentials stay local.
func allowed(r *http.Request) bool {
	u := r.URL
	if u == nil || u.Opaque != "" || u.User != nil || u.Fragment != "" ||
		u.RawPath != "" || path.Clean(u.Path) != u.Path || r.Header.Get("Upgrade") != "" {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		return false
	}
	if tail, ok := strings.CutPrefix(u.Path, "/api/v1/runs/"); ok {
		id, action, extra := strings.Cut(tail, "/")
		if id == "" {
			return false
		}
		if r.Method == http.MethodGet {
			return !extra || action == "context" || action == "input.bundle"
		}
		switch action {
		case "heartbeat", "complete", "artifacts", "block", "request_scope", "scope-preservation":
			return true
		}
		return false
	}
	switch u.Path {
	case "/api/v1/runner/tests":
		return r.Method == http.MethodGet || r.Method == http.MethodPost
	case "/api/v1/runner/pr-inspection", "/api/v1/runner/pr-inspection/status":
		return r.Method == http.MethodGet && u.RawQuery == ""
	case "/api/v1/runner/pr-inspection/receipt":
		return r.Method == http.MethodPost && u.RawQuery == ""
	case "/api/v1/runner/state":
		return r.Method == http.MethodGet
	case "/api/v1/runner/node-delivery/next", "/api/v1/runner/node-delivery/authorize", "/api/v1/runner/node-delivery/receipt", "/api/v1/runner/node-delivery/input":
		return r.Method == http.MethodPost
	case "/api/v1/runner/register", "/api/v1/runner/claim", "/api/v1/runner/claim-retire", "/api/v1/runner/presence", "/api/v1/runner/runtime-identity", "/api/v1/runner/requirements":
		return r.Method == http.MethodPost
	}
	return false
}

type runnerTransport struct {
	authority string
	https     *http.Transport
}

func (rt runnerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if !allowed(r) || r.URL.Scheme != "https" || r.URL.Host != rt.authority ||
		(r.Host != "" && r.Host != rt.authority) {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, errors.New("request is outside the configured Runner transport")
	}
	return rt.https.RoundTrip(r)
}

// RoundTripper never resolves or directly dials the inner origin. Trust the
// explicit Center roots only, without carrying over outer client credentials.
func (cfg ClientConfig) RoundTripper(centerURL string, innerTLS *tls.Config) (http.RoundTripper, error) {
	u, err := origin(centerURL, "https")
	if err != nil || cfg.role != runnerRole || cfg.outer == nil || innerTLS == nil ||
		innerTLS.RootCAs == nil || innerTLS.InsecureSkipVerify ||
		(innerTLS.ServerName != "" && innerTLS.ServerName != u.Hostname()) {
		return nil, errors.New("relay requires runner configuration and verified Center HTTPS")
	}
	inner := &tls.Config{
		MinVersion: max(tls.VersionTLS13, innerTLS.MinVersion), RootCAs: innerTLS.RootCAs.Clone(),
		ServerName: u.Hostname(), NextProtos: []string{"http/1.1"},
		VerifyConnection: innerTLS.VerifyConnection,
	}
	target := address(u)
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if network != "tcp" || addr != target {
			return nil, errors.New("unexpected Center address")
		}
		ws, err := cfg.connect(ctx)
		if err != nil {
			return nil, err
		}
		tunnel := tls.Client(innerConn(context.Background(), ws), inner)
		hs, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := tunnel.HandshakeContext(hs); err != nil {
			ws.CloseNow()
			return nil, errors.New("relay Center TLS handshake failed")
		}
		return tunnel, nil
	}
	return runnerTransport{u.Host, &http.Transport{
		DialTLSContext: dial, DisableKeepAlives: true, DisableCompression: true,
		ResponseHeaderTimeout: 90 * time.Second, MaxResponseHeaderBytes: 64 << 10,
	}}, nil
}
