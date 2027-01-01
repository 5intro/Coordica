package gitops

import (
	"errors"
	"strings"
)

// NetworkError never retains transport output, URLs, paths or credentials.
type NetworkError struct{ Code string }

func (e *NetworkError) Error() string { _, msg := networkMessage(e.Code); return msg }

func networkMessage(code string) (string, string) {
	switch code {
	case "tls":
		return code, "Git TLS 证书验证失败；核对系统时间、受信证书及代理，不要关闭 TLS 校验。"
	case "git_auth":
		return code, "Git 非交互认证失败；请核对当前主机的仓库授权与凭据配置。"
	case "proxy":
		return code, "Git 代理不可用或需要认证；请核对 Git 专用代理设置。"
	case "network":
		return code, "Git 网络连接失败；请核对网络与 Git 专用代理设置。"
	}
	return "", ""
}

func classifyNetworkStderr(stderr string) string {
	s := strings.ToLower(stderr)
	for _, p := range []string{"ssl certificate problem", "certificate verification failed", "certificate verify failed", "certificate has expired", "sec_e_untrusted_root", "cert_e_untrustedroot", "unable to get local issuer certificate", "ssl: no alternative certificate", "server certificate verification failed"} {
		if strings.Contains(s, p) {
			return "tls"
		}
	}
	for _, p := range []string{"could not resolve proxy", "proxy connect aborted", "proxy authentication required", "proxy connection", "connect tunnel failed", "returned error: 407", "http code 407"} {
		if strings.Contains(s, p) {
			return "proxy"
		}
	}
	for _, p := range []string{"authentication failed", "could not read username", "could not read password", "terminal prompts disabled", "invalid username or token", "returned error: 401", "returned error: 403", "permission denied (publickey)"} {
		if strings.Contains(s, p) {
			return "git_auth"
		}
	}
	for _, p := range []string{"could not resolve host", "failed to connect", "connection timed out", "connection refused", "network is unreachable", "connection reset by peer", "operation timed out"} {
		if strings.Contains(s, p) {
			return "network"
		}
	}
	return ""
}

func NetworkFailure(err error) (string, string) {
	var fault *NetworkError
	if errors.As(err, &fault) {
		return networkMessage(fault.Code)
	}
	return "", ""
}
