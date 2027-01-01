package networkconfig

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// HTTPProxy is based on a resolved private profile rather than the process-wide
// cached net/http proxy environment. Default transport TLS settings remain intact.
func HTTPProxy(profile map[string]string) func(*http.Request) (*url.URL, error) {
	return func(r *http.Request) (*url.URL, error) {
		host := strings.ToLower(r.URL.Hostname())
		ip := net.ParseIP(host)
		if host == "localhost" || ip != nil && ip.IsLoopback() || excluded(host, r.URL.Port(), r.URL.Scheme, profile["NO_PROXY"]) {
			return nil, nil
		}
		value := profile["HTTP_PROXY"]
		if r.URL.Scheme == "https" {
			value = profile["HTTPS_PROXY"]
		}
		if value == "" {
			value = profile["ALL_PROXY"]
		}
		if value == "" {
			return nil, nil
		}
		return url.Parse(value)
	}
}

func excluded(host, port, scheme, pattern string) bool {
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	for _, entry := range strings.Split(pattern, ",") {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		if entry == "*" {
			return true
		}
		if _, block, err := net.ParseCIDR(entry); err == nil {
			if ip := net.ParseIP(host); ip != nil && block.Contains(ip) {
				return true
			}
			continue
		}
		if h, p, err := net.SplitHostPort(entry); err == nil {
			if p != port {
				continue
			}
			entry = h
		}
		entry = strings.TrimPrefix(entry, "*")
		entry = strings.Trim(entry, "[]")
		if strings.HasPrefix(entry, ".") {
			if strings.HasSuffix(host, entry) {
				return true
			}
		} else if host == entry || strings.HasSuffix(host, "."+entry) {
			return true
		}
	}
	return false
}
