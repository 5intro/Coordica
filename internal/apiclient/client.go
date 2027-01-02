// Package apiclient is the transport shared by human CLI and restricted MCP.
package apiclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"coordica/internal/domain"
	"coordica/internal/relay"
)

const maxResponseBytes = 16 << 20

// HTTPError preserves the center's status for transports that need to
// distinguish rejected requests from network failures. HTML error pages and
// undeclared fields are never included in the error.
type HTTPError struct {
	Status  int
	Problem domain.Problem
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Problem.Message)
}

type Client struct {
	base, token, scope string
	http               *http.Client
}

func New(center, token, ca string) (*Client, error) {
	var roots []byte
	if ca != "" {
		data, err := os.ReadFile(ca)
		if err != nil {
			return nil, err
		}
		if len(data) == 0 {
			return nil, errors.New("invalid CA certificate")
		}
		roots = data
	}
	return newClient(center, token, roots, nil, false)
}

// NewRelayedRunner shares the same validated, fixed destination between the
// node's local console and its streaming bundle/lease client. Neither dials the
// inner HTTPS origin directly, even if the relay becomes unavailable.
func NewRelayedRunner(center, token, configFile string, ca []byte, pinLeaf bool) (*Client, *http.Client, error) {
	if len(ca) == 0 || configFile == "" {
		return nil, nil, errors.New("relay requires both a Center CA and a Runner relay configuration")
	}
	cfg, err := relay.LoadClient(configFile)
	if err != nil {
		return nil, nil, err
	}
	api, err := newClient(center, token, ca, &cfg, pinLeaf)
	if err != nil {
		return nil, nil, err
	}
	raw := *api.http
	raw.Timeout = time.Minute
	return api, &raw, nil
}

// CheckRelayCenterValidity rejects an out-of-date inner identity at startup
// on both peers. The TLS handshake still verifies the presented chain and name.
func CheckRelayCenterValidity(leaf *x509.Certificate) error {
	now := time.Now()
	if now.Before(leaf.NotBefore) {
		return errors.New("relay Center TLS certificate is not yet valid; check the clock and certificate")
	}
	if !now.Before(leaf.NotAfter) {
		return errors.New("relay Center TLS certificate has expired; check the clock and arrange certificate renewal")
	}
	return nil
}

func newClient(center, token string, ca []byte, via *relay.ClientConfig, pinLeaf bool) (*Client, error) {
	u, e := url.Parse(center)
	if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" {
		return nil, errors.New("invalid center URL")
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if u.Scheme != "https" && !(u.Scheme == "http" && (host == "localhost" || ip != nil && ip.IsLoopback())) {
		return nil, errors.New("LAN connections require HTTPS")
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	base := strings.TrimRight(center, "/")
	authority := sha256.New()
	_, _ = io.WriteString(authority, base+"\x00")
	if len(ca) > 0 {
		pool := x509.NewCertPool()
		if via == nil {
			if system, err := x509.SystemCertPool(); err == nil {
				pool = system
			}
		}
		if !pool.AppendCertsFromPEM(ca) {
			return nil, errors.New("invalid CA certificate")
		}
		cfg.RootCAs = pool
		_, _ = authority.Write(ca)
	}
	var transport http.RoundTripper = &http.Transport{TLSClientConfig: cfg}
	if via != nil {
		if u.Scheme != "https" || u.ForceQuery || strings.Contains(center, "#") {
			return nil, errors.New("relay requires a plain HTTPS Center origin")
		}
		cfg.MinVersion = tls.VersionTLS13
		cfg.ServerName = u.Hostname()
		if pinLeaf {
			// An invitation names a specific Center leaf, even when that
			// self-signed certificate could also sign other certificates.
			block, rest := pem.Decode(ca)
			if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
				return nil, errors.New("invalid invited Center certificate")
			}
			leaf, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, errors.New("invalid invited Center certificate")
			}
			if err := CheckRelayCenterValidity(leaf); err != nil {
				return nil, err
			}
			cfg.VerifyConnection = func(state tls.ConnectionState) error {
				if len(state.PeerCertificates) == 0 || !bytes.Equal(state.PeerCertificates[0].Raw, block.Bytes) {
					return errors.New("Center certificate does not match the invitation")
				}
				return nil
			}
		}
		transport, e = via.RoundTripper(base, cfg)
		if e != nil {
			return nil, e
		}
	}
	h := &http.Client{
		Timeout: 90 * time.Second, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect refused") },
	}
	return &Client{base: base, token: strings.TrimSpace(token), scope: hex.EncodeToString(authority.Sum(nil)), http: h}, nil
}

// TrustScope identifies this client's Center origin and configured CA bytes.
// It contains no access token and does not attest a server's current identity.
func (c *Client) TrustScope() string { return c.scope }

func (c *Client) Do(ctx context.Context, method, path, key string, input any) (json.RawMessage, error) {
	if !strings.HasPrefix(path, "/api/v1/") || strings.Contains(path, "..") || strings.ContainsAny(path, "?#") {
		return nil, errors.New("invalid API path")
	}
	return c.request(ctx, method, path, key, input, true)
}

// PublicHealth queries only the fixed public endpoint and never sends credentials.
func (c *Client) PublicHealth(ctx context.Context) (domain.CenterHealth, error) {
	var health domain.CenterHealth
	raw, err := c.request(ctx, "GET", "/healthz", "", nil, false)
	if err != nil {
		return health, err
	}
	if err = json.Unmarshal(raw, &health); err != nil || health.Status != "ok" || health.APIVersion != domain.APIVersion {
		return health, errors.New("invalid public center health")
	}
	return health, nil
}

func (c *Client) request(ctx context.Context, method, path, key string, input any, authenticated bool) (json.RawMessage, error) {
	var body io.Reader
	if input != nil {
		b, e := json.Marshal(input)
		if e != nil {
			return nil, e
		}
		body = bytes.NewReader(b)
	}
	req, e := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if e != nil {
		return nil, e
	}
	if authenticated {
		req.Header.Set("Authorization", "Bearer "+c.token)
		if method == http.MethodGet && path == "/api/v1/runner/state" {
			// P2 consoles reject every task that has no local Run.
			req.Header.Set("X-Coordica-Assigned-Tasks", "1")
			req.Header.Set("X-Coordica-Dispatch-Diagnostics", "1")
		}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	res, e := c.http.Do(req)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	b, e := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if e != nil {
		return nil, e
	}
	if res.StatusCode/100 != 2 {
		problem := domain.Problem{Code: "upstream_error", Message: "center rejected the request"}
		if len(b) <= 64<<10 {
			var parsed domain.Problem
			if json.Unmarshal(b, &parsed) == nil && parsed.Code != "" && parsed.Message != "" {
				problem = parsed
			}
		}
		return nil, &HTTPError{Status: res.StatusCode, Problem: problem}
	}
	if len(b) > maxResponseBytes {
		return nil, errors.New("center response exceeds 16 MiB")
	}
	if !json.Valid(b) {
		return nil, errors.New("center returned invalid JSON")
	}
	return b, nil
}

// CloseIdleConnections releases transport resources when a short-lived caller
// reloads its protected startup profile. It does not cancel an active request.
func (c *Client) CloseIdleConnections() { c.http.CloseIdleConnections() }
