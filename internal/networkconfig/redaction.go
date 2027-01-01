package networkconfig

import (
	"net/url"
	"os"
	"slices"
	"strings"
)

// SecretValues enumerates known proxy origins and decoded/encoded credential
// parts only for local redaction. It must never be logged or sent to the UI.
func SecretValues() []string {
	var values []string
	for _, entry := range os.Environ() {
		k, v, ok := strings.Cut(entry, "=")
		k = strings.ToUpper(k)
		if !ok || v == "" {
			continue
		}
		wanted := false
		for _, key := range proxyKeys {
			if k == key || strings.HasPrefix(k, "COORDICA_") && strings.HasSuffix(k, "_"+key) {
				wanted = true
				break
			}
		}
		if wanted && v != "*" {
			values = append(values, v)
		}
	}
	for _, c := range []Component{Update, Git, Model, Sandbox} {
		profile, err := ResolveLocal(c)
		if err != nil {
			continue
		}
		for _, v := range profile {
			if v != "" && v != "*" {
				values = append(values, v)
			}
		}
	}
	for _, value := range slices.Clone(values) {
		u, err := url.Parse(value)
		if err != nil || u.User == nil {
			continue
		}
		values = append(values, u.User.String(), u.User.Username())
		if p, ok := u.User.Password(); ok && p != "" {
			values = append(values, p, url.QueryEscape(p), url.PathEscape(p))
		}
	}
	// Replace complete origins before shorter components.
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	return values
}
func Redact(text string) string {
	for _, v := range SecretValues() {
		if v != "" {
			text = strings.ReplaceAll(text, v, "[redacted]")
		}
	}
	return text
}
