package networkconfig

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"time"
)

type ProbeResult struct {
	Component Component `json:"component"`
	Stage     string    `json:"stage"`
	Code      string    `json:"code"`
	CheckedAt time.Time `json:"checked_at"`
}

// ProbeTransport tests only an explicitly selected local transport against a
// fixed HTTPS endpoint. This is not model authentication, a Git fetch, or a
// check from inside a native command sandbox. No credential-bearing requests,
// redirect or arbitrary remote destinations are accepted.
func ProbeTransport(ctx context.Context, c Component) ProbeResult {
	return probeTransport(ctx, c, "https://github.com/")
}
func probeTransport(ctx context.Context, c Component, endpoint string) ProbeResult {
	result := ProbeResult{Component: c, Stage: "host_https_transport", Code: "configuration", CheckedAt: time.Now().UTC()}
	profile, err := ResolveLocal(c)
	if err != nil {
		return result
	}
	original, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return result
	}
	base := original.Clone()
	base.Proxy = HTTPProxy(profile)
	base.DisableKeepAlives = true
	defer base.CloseIdleConnections()
	client := &http.Client{Transport: base, Timeout: 7 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, endpoint, nil)
	if err != nil {
		return result
	}
	resp, err := client.Do(req)
	if err != nil {
		result.Code = "network"
		var cert *tls.CertificateVerificationError
		var unknown x509.UnknownAuthorityError
		var netErr net.Error
		if errors.As(err, &cert) || errors.As(err, &unknown) {
			result.Code = "tls"
		} else if errors.As(err, &netErr) && netErr.Timeout() {
			result.Code = "timeout"
		} else if profile["HTTPS_PROXY"] != "" || profile["ALL_PROXY"] != "" {
			result.Code = "proxy_or_network"
		}
		return result
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusProxyAuthRequired {
		result.Code = "proxy_auth"
		return result
	}
	if resp.StatusCode >= 500 {
		result.Code = "remote_or_proxy_error"
		return result
	}
	result.Code = "transport_reached"
	return result
}
