package gitops

import (
	"slices"
	"strings"
	"testing"
)

func TestGitUsesOnlyGitProxy(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://ambient.invalid")
	t.Setenv("COORDICA_UPDATE_HTTPS_PROXY", "http://update.invalid")
	t.Setenv("COORDICA_MODEL_HTTPS_PROXY", "http://model.invalid")
	t.Setenv("COORDICA_GIT_PROXY_MODE", "custom")
	t.Setenv("COORDICA_GIT_HTTPS_PROXY", "http://git.invalid")
	spec, err := gitCommandSpec(New("git"), "", nil, "version")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(spec.Env, "HTTPS_PROXY=http://git.invalid") {
		t.Fatal("Git proxy missing")
	}
	for _, e := range spec.Env {
		if strings.Contains(e, "update.invalid") || strings.Contains(e, "model.invalid") || strings.Contains(e, "ambient.invalid") {
			t.Fatal("wrong component")
		}
	}
}
