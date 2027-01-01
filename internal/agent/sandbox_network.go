package agent

import (
	"errors"
	"net/url"
	"strings"

	"coordica/internal/networkconfig"
)

var errSandboxProxyPolicy = errors.New("原生沙箱代理策略不可用；请使用无凭据的专用代理地址或在本机核对受支持配置")

// Native Codex supports per-variable shell environment filters and explicit
// values. The model process keeps its own environment; command children use the
// isolated profile without enabling network access or loosening sandbox rules.
// No credentials or arbitrary script text are serialized into CLI arguments.
func sandboxProxyArgs(model, sandbox map[string]string) ([]string, error) {
	var args []string
	for _, key := range windowsProbeProxyKeys {
		if model[key] == sandbox[key] {
			continue
		}
		value := sandbox[key]
		if value == "" {
			args = append(args, "--config", "shell_environment_policy.filters."+key+"='exclude'")
			continue
		}
		if len(value) > 2048 || strings.ContainsAny(value, "\x00\r\n\t'\"%!^&|<>()\\") {
			return nil, errSandboxProxyPolicy
		}
		if key == "NO_PROXY" && !networkconfig.ValidBypassList(value) {
			return nil, errSandboxProxyPolicy
		}
		if key != "NO_PROXY" {
			u, err := url.Parse(value)
			if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return nil, errSandboxProxyPolicy
			}
		}
		args = append(args, "--config", "shell_environment_policy.set."+key+"='"+value+"'")
	}
	return args, nil
}

func isolatedSandboxProxy(req *Request) error {
	model, err := networkconfig.ResolveLocal(networkconfig.Model)
	if err != nil {
		return errSandboxProxyPolicy
	}
	sandbox, err := networkconfig.ResolveLocal(networkconfig.Sandbox)
	if err != nil {
		return errSandboxProxyPolicy
	}
	args, err := sandboxProxyArgs(model, sandbox)
	if err != nil {
		return err
	}
	req.nativeShellProxyArgs = args
	req.nativeShellProxyKeys = map[string]bool{}
	for k, v := range sandbox {
		if v != "" {
			req.nativeShellProxyKeys[k] = true
		}
	}
	return nil
}
