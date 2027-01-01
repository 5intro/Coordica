package agent

import (
	"slices"
	"strings"
	"testing"
)

func TestModelEnvironmentDoesNotLeakDedicatedProxies(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://ambient.invalid")
	t.Setenv("COORDICA_UPDATE_HTTPS_PROXY", "http://update.invalid")
	t.Setenv("COORDICA_GIT_HTTPS_PROXY", "http://git.invalid")
	t.Setenv("COORDICA_MODEL_PROXY_MODE", "custom")
	t.Setenv("COORDICA_MODEL_HTTPS_PROXY", "http://model.invalid")
	for _, role := range []string{"leader", "implement", "review"} {
		env := executionEnv(Request{Role: role})
		if !slices.Contains(env, "HTTPS_PROXY=http://model.invalid") {
			t.Fatal("model proxy missing", role)
		}
		for _, e := range env {
			if strings.Contains(e, "update.invalid") || strings.Contains(e, "git.invalid") || strings.Contains(e, "ambient.invalid") {
				t.Fatal("wrong component", role)
			}
		}
	}
}
