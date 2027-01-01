// Package networkconfig resolves machine-local component proxy profiles.
// Task, Runner and remote inputs must never select a transport configuration.
package networkconfig

import (
	"errors"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
)

type Component string

const (
	Update  Component = "UPDATE"
	Git     Component = "GIT"
	Model   Component = "MODEL"
	Sandbox Component = "SANDBOX"
)

var proxyKeys = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"}

var legacy struct {
	sync.RWMutex
	shared string
}

// SetLegacySharedProxy preserves the explicit old local https_proxy setting,
// documented as native-model networking and formerly process-global. It remains
// a compatibility default for inherit mode only, without mutating os.Environ.
// A component-specific custom/direct profile overrides it.
func SetLegacySharedProxy(value string) {
	legacy.Lock()
	defer legacy.Unlock()
	legacy.shared = value
}

func ResolveLocal(c Component) (map[string]string, error) {
	legacy.RLock()
	value := legacy.shared
	legacy.RUnlock()
	activeSettings.RLock()
	settings := activeSettings.value
	activeSettings.RUnlock()
	return Resolve(append(savedEnvironment(settings, c), os.Environ()...), c, value)
}

func resolveMap(env []string) map[string]string {
	m := map[string]string{}
	for _, entry := range env {
		k, v, ok := strings.Cut(entry, "=")
		if ok {
			m[strings.ToUpper(k)] = v
		}
	}
	return m
}

// Resolve accepts inherit (ambient plus per-key overrides), custom (only
// component-specific values) and direct (no proxy). A dedicated empty value
// clears the inherited key. Validation errors deliberately omit values.
func Resolve(env []string, c Component, legacyShared string) (map[string]string, error) {
	if c != Update && c != Git && c != Model && c != Sandbox {
		return nil, errors.New("unknown network component")
	}
	source := resolveMap(env)
	prefix := "COORDICA_" + string(c) + "_"
	mode := source[prefix+"PROXY_MODE"]
	if mode == "" {
		mode = "inherit"
	}
	result := map[string]string{}
	switch mode {
	case "direct":
		return result, nil
	case "inherit":
		for _, k := range proxyKeys {
			if v := source[k]; v != "" {
				result[k] = v
			}
		}
	case "custom":
	default:
		return nil, errors.New("invalid component proxy mode")
	}
	if legacyShared != "" && mode == "inherit" {
		result["HTTPS_PROXY"] = legacyShared
	}
	for _, k := range proxyKeys {
		if v, ok := source[prefix+k]; ok {
			if v == "" {
				delete(result, k)
			} else {
				result[k] = v
			}
		}
	}
	for k, v := range result {
		if strings.ContainsAny(v, "\x00\r\n") {
			return nil, errors.New("invalid component proxy value")
		}
		if k == "NO_PROXY" {
			continue
		}
		u, err := url.Parse(v)
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5" && u.Scheme != "socks5h") ||
			u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || (u.Path != "" && u.Path != "/") {
			return nil, errors.New("invalid component proxy origin")
		}
	}
	return result, nil
}

func isPrivateProxy(entry string) bool {
	k, _, _ := strings.Cut(entry, "=")
	k = strings.ToUpper(k)
	for _, c := range []Component{Update, Git, Model, Sandbox} {
		prefix := "COORDICA_" + string(c) + "_"
		if k == prefix+"PROXY_MODE" {
			return true
		}
		for _, p := range proxyKeys {
			if k == prefix+p {
				return true
			}
		}
	}
	return false
}

// ChildEnvironment strips all inherited proxy spellings (including mixed-case
// Windows environment keys) and all private selectors before applying the
// resolved component profile. It does not change the process environment.
func ChildEnvironment(env []string, profile map[string]string) []string {
	out := make([]string, 0, len(env)+len(profile))
	for _, entry := range env {
		k, _, _ := strings.Cut(entry, "=")
		k = strings.ToUpper(k)
		if isPrivateProxy(entry) {
			continue
		}
		skip := false
		for _, p := range proxyKeys {
			if k == p {
				skip = true
				break
			}
		}
		if !skip {
			out = append(out, entry)
		}
	}
	for _, k := range proxyKeys {
		if value := profile[k]; value != "" {
			out = append(out, k+"="+value)
			// POSIX clients such as curl intentionally prefer lower-case
			// proxy variables. Export equivalent aliases, never conflicting
			// legacy values. Windows environment names are case insensitive.
			if runtime.GOOS != "windows" {
				out = append(out, strings.ToLower(k)+"="+value)
			}
		}
	}
	return out
}
