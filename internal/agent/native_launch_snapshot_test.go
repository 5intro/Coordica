package agent

import (
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Synthetic local configuration only. No model, credentials or sandbox OS
// actions. The same frozen model-profile map generates the child env and the
// lower-privilege command-shell difference, even if ambient proxy changes.
func TestWindowsNativeLaunchConfigurationSnapshot(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://ambient-before.invalid")
	t.Setenv("COORDICA_UPDATE_HTTPS_PROXY", "http://updater-only.invalid")
	t.Setenv("COORDICA_GIT_HTTPS_PROXY", "http://git-only.invalid")
	for _, role := range []string{"implement", "review", "leader"} {
		for _, launcher := range []string{"codex.exe", "codex.cmd"} {
			req := Request{Role: role, Executable: launcher, nativeSandboxMode: "elevated"}
			model := map[string]string{"HTTPS_PROXY": "http://model-old.invalid:81", "HTTP_PROXY": "http://model-old.invalid:81"}
			shell := map[string]string{"HTTPS_PROXY": "http://sandbox-old.invalid:82", "NO_PROXY": "localhost"}
			if err := captureNativeProxyProfiles(&req, model, shell); err != nil {
				t.Fatal(err)
			}
			first := executionEnv(req)
			pinned := windowsNativeConfigArgs(req, req.nativeSandboxMode)
			if !slices.Contains(first, "HTTPS_PROXY=http://model-old.invalid:81") ||
				strings.Contains(strings.Join(first, "\n"), "updater-only.invalid") ||
				strings.Contains(strings.Join(first, "\n"), "git-only.invalid") {
				t.Fatal("wrong model environment")
			}
			if !slices.Contains(pinned, "approval_policy="+codexEffortValue(launcher, "never")) ||
				!slices.Contains(pinned, "windows.sandbox="+codexEffortValue(launcher, "elevated")) ||
				!slices.Contains(pinned, "shell_environment_policy.filters.HTTP_PROXY='exclude'") ||
				!slices.Contains(pinned, "shell_environment_policy.set.HTTPS_PROXY='http://sandbox-old.invalid:82'") {
				t.Fatal("missing expected launch contract")
			}
			// Later changes cannot make the actual process use old model env
			// with diffs computed from a newly resolved model profile.
			t.Setenv("HTTPS_PROXY", "http://ambient-after.invalid")
			model["HTTPS_PROXY"] = "http://model-new.invalid"
			shell["HTTPS_PROXY"] = "http://sandbox-new.invalid"
			if !slices.Equal(first, executionEnv(req)) || !slices.Equal(pinned, windowsNativeConfigArgs(req, req.nativeSandboxMode)) {
				t.Fatal("launch snapshot drifted")
			}
			if runtime.GOOS == "windows" {
				def, _ := DefaultRegistry().Resolve("codex")
				args := launchArgs(def, req)
				if !nativeCodexLaunchContract(def, req) ||
					!slices.Contains(args, "--ignore-user-config") ||
					slices.Contains(args, "danger-full-access") {
					t.Fatal("formal argv no longer enforces original launch policy")
				}
				for _, config := range pinned {
					if !slices.Contains(args, config) {
						t.Fatal("formal missing captured config")
					}
				}
			}
		}
	}
}

func TestWindowsNativeCapturedProxyDirectAndRejectedSecret(t *testing.T) {
	req := Request{Role: "review"}
	m := map[string]string{"HTTPS_PROXY": "http://model.invalid"}
	if err := captureNativeProxyProfiles(&req, m, nil); err != nil ||
		!slices.Contains(req.nativeShellProxyArgs, "shell_environment_policy.filters.HTTPS_PROXY='exclude'") ||
		len(req.nativeShellProxyKeys) != 0 {
		t.Fatal("direct shell retained model proxy", err)
	}
	invalid := Request{Role: "implement"}
	if err := captureNativeProxyProfiles(&invalid, m, map[string]string{"HTTPS_PROXY": "http://fixture:fixture-secret@sandbox.invalid"}); err == nil || invalid.nativeLaunchEnv != nil || invalid.nativeShellProxyArgs != nil {
		t.Fatal("invalid proxy partially prepared")
	}
}
