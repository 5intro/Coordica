package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// This local protocol fixture emulates the profile's result. Unlike a real
// sandbox, it does not claim OS confinement; native EXE/CMD transport tests
// simply exercise the actual process and receipt contracts.
func fakeWindowsSandboxProbe() {
	args := os.Args
	keys := configuredProxyKeys(os.Environ())
	// Expected configuration pairs precede sandbox. Emulate only the literal
	// filters/set grammar used by the fixture, never execute supplied text.
	if len(args) < 12 {
		os.Exit(2)
	}
	approvalPinned := false
	for len(args) > 3 && args[3] == "--config" {
		if len(args) < 14 {
			os.Exit(2)
		}
		key, value, ok := strings.Cut(args[4], "=")
		if !ok {
			os.Exit(2)
		}
		switch {
		case key == "approval_policy" && (value == `"never"` || value == "'never'") && !approvalPinned:
			approvalPinned = true
		case strings.HasPrefix(key, "shell_environment_policy.filters.") && value == "'exclude'":
			delete(keys, strings.TrimPrefix(key, "shell_environment_policy.filters."))
		case strings.HasPrefix(key, "shell_environment_policy.set.") && strings.HasPrefix(value, "'") && strings.HasSuffix(value, "'"):
			keys[strings.TrimPrefix(key, "shell_environment_policy.set.")] = true
		default:
			os.Exit(2)
		}
		args = append(args[:3], args[5:]...)
	}
	if !approvalPinned || len(args) != 12 || !slices.Contains([]string{
		`windows.sandbox="elevated"`, `windows.sandbox="unelevated"`,
		"windows.sandbox='elevated'", "windows.sandbox='unelevated'",
	}, args[2]) || !slices.Contains([]string{":workspace", ":read-only"}, args[5]) ||
		!slices.Equal(args[3:5], []string{"sandbox", "-P"}) ||
		!slices.Equal(args[6:8], []string{"--include-managed-config", "--"}) ||
		!strings.EqualFold(filepath.Base(args[8]), "cmd.exe") ||
		!slices.Equal(args[9:11], []string{"/d", "/c"}) ||
		filepath.IsAbs(args[11]) || filepath.Base(args[11]) != windowsProbeScriptName {
		os.Exit(2)
	}
	dir := filepath.Dir(args[11])
	if !strings.HasPrefix(filepath.Base(dir), "coordica-native-probe-") || filepath.Dir(dir) != "." {
		os.Exit(2)
	}
	script, err := os.ReadFile(args[11])
	if err != nil || string(script) != windowsProbeScript {
		os.Exit(2)
	}
	input, err := os.ReadFile(filepath.Join(dir, "input.txt"))
	if err != nil || !strings.HasPrefix(string(input), "coordica-sandbox-probe-") {
		os.Exit(2)
	}
	fmt.Print(string(input))
	for _, key := range windowsProbeProxyKeys {
		if keys[key] {
			fmt.Println("COORDICA_PROXY_" + key)
		}
	}
	if args[5] == ":read-only" {
		fmt.Println("COORDICA_CREATE_DENIED")
		fmt.Println("COORDICA_OVERWRITE_DENIED")
	} else {
		if os.WriteFile(filepath.Join(dir, "output.txt"), input, 0600) != nil || os.WriteFile(filepath.Join(dir, "existing.txt"), input, 0600) != nil {
			os.Exit(2)
		}
		fmt.Println("COORDICA_CREATE_OK")
		fmt.Println("COORDICA_OVERWRITE_OK")
	}
}
