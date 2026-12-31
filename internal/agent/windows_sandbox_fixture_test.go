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
	if len(os.Args) != 12 || !slices.Contains([]string{
		`windows.sandbox="elevated"`, `windows.sandbox="unelevated"`,
		"windows.sandbox='elevated'", "windows.sandbox='unelevated'",
	}, os.Args[2]) || !slices.Contains([]string{":workspace", ":read-only"}, os.Args[5]) ||
		!slices.Equal(os.Args[3:5], []string{"sandbox", "-P"}) ||
		!slices.Equal(os.Args[6:8], []string{"--include-managed-config", "--"}) ||
		!strings.EqualFold(filepath.Base(os.Args[8]), "cmd.exe") ||
		!slices.Equal(os.Args[9:11], []string{"/d", "/c"}) ||
		filepath.IsAbs(os.Args[11]) || filepath.Base(os.Args[11]) != windowsProbeScriptName {
		os.Exit(2)
	}
	dir := filepath.Dir(os.Args[11])
	if !strings.HasPrefix(filepath.Base(dir), "coordica-native-probe-") || filepath.Dir(dir) != "." {
		os.Exit(2)
	}
	script, err := os.ReadFile(os.Args[11])
	if err != nil || string(script) != windowsProbeScript {
		os.Exit(2)
	}
	input, err := os.ReadFile(filepath.Join(dir, "input.txt"))
	if err != nil || !strings.HasPrefix(string(input), "coordica-sandbox-probe-") {
		os.Exit(2)
	}
	fmt.Print(string(input))
	keys := configuredProxyKeys(os.Environ())
	for _, key := range windowsProbeProxyKeys {
		if keys[key] {
			fmt.Println("COORDICA_PROXY_" + key)
		}
	}
	if os.Args[5] == ":read-only" {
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
