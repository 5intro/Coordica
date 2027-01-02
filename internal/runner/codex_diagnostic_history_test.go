package runner

import (
	"coordica/internal/agent"
	"strings"
	"testing"
)

func TestCodexDiagnosticHistoryPersistsIndependentRolesWithoutSecrets(t *testing.T) {
	r := &Runner{config: Config{DataDir: t.TempDir()}}
	r.recordCodexDiscovery(agent.Capability{Available: true, Version: "codex-cli 0.180.0-alpha.5.1", ExecutableSource: "appx_store", DesktopVersion: "1.2.3.4", DiscoveryCode: "ready", Executable: "private-secret-path"})
	r.recordCodexRoleSuccess("implement", true)
	r.recordCodexRoleSuccess("review", false)
	d := r.codexDiagnostics()
	if d == nil || d.LastDiscoveryAt == nil || d.CLI != "0.180.0-alpha.5.1" || d.DesktopVersion != "1.2.3.4" || len(d.Roles) != 2 || d.Roles[0].LastDiagnosticSuccessAt == nil || d.Roles[1].LastDiagnosticSuccessAt != nil || d.Roles[1].LastCommandSuccessAt == nil {
		t.Fatalf("wrong history: %+v", d)
	}
	// Failed discovery must not promote a prior version or change the
	// historical success timestamp. Unbounded paths should never escape.
	r.recordCodexDiscovery(agent.Capability{ExecutableSource: "C:/private-secret-path", DiscoveryCode: "script_target_unavailable"})
	again := (&Runner{config: r.config}).codexDiagnostics()
	if again == nil || again.Source != "" || again.CLI != "" || again.DesktopVersion != "" || again.LastDiscoveryAt == nil || !again.LastDiscoveryAt.Equal(*d.LastDiscoveryAt) {
		t.Fatal(again)
	}
	if strings.Contains(again.Source, "private") || len(again.Roles) != 2 {
		t.Fatal(again)
	}
}

func TestCodexDiagnosticDesktopVersionSourceAndValidation(t *testing.T) {
	r := &Runner{config: Config{DataDir: t.TempDir()}}
	for _, tc := range []struct{ source, desktop, want string }{
		{"appx_store", "1.2.3.4", "1.2.3.4"},
		{"appx_store", "1.2.3.5", "1.2.3.5"},
		{"appx_store", "C:/private-target", ""},
		{"signed_path", "1.2.3.5", ""},
		{"appx_store", "123456.2.3.4", ""},
	} {
		r.recordCodexDiscovery(agent.Capability{Available: true, Version: "codex-cli 0.180.0-alpha.5.1", ExecutableSource: tc.source, DiscoveryCode: "ready", DesktopVersion: tc.desktop})
		if d := r.codexDiagnostics(); d == nil || d.DesktopVersion != tc.want {
			t.Fatalf("unexpected desktop version for %q: %+v", tc.source, d)
		}
	}
}
