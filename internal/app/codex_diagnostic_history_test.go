package app

import (
	"coordica/internal/domain"
	"testing"
	"time"
)

func TestCodexDiagnosticHistoryAcceptsOnlyFiniteMetadata(t *testing.T) {
	now := time.Now().UTC()
	d := domain.NodeCodexDiagnostics{Source: "appx_store", DiscoveryCode: "ready", CLI: "0.180.0-alpha.5.1", DesktopVersion: "1.2.3.4", LastDiscoveryAt: &now, Roles: []domain.NodeCodexRoleHistory{{Role: "implement", LastCommandSuccessAt: &now}}}
	if !validCodexDiagnostics(&d, now) {
		t.Fatal("valid bounded history rejected")
	}
	for _, tc := range []struct {
		name string
		edit func(*domain.NodeCodexDiagnostics)
	}{
		{"path", func(d *domain.NodeCodexDiagnostics) { d.Source = "C:/private" }},
		{"credential", func(d *domain.NodeCodexDiagnostics) { d.DiscoveryCode = "token=private" }},
		{"raw cli output", func(d *domain.NodeCodexDiagnostics) { d.CLI = "error private path" }},
		{"duplicate role", func(d *domain.NodeCodexDiagnostics) { d.Roles = append(d.Roles, d.Roles[0]) }},
		{"future", func(d *domain.NodeCodexDiagnostics) { v := now.Add(24 * time.Hour); d.LastDiscoveryAt = &v }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := d
			tc.edit(&c)
			if validCodexDiagnostics(&c, now) {
				t.Fatal("unsafe history accepted")
			}
		})
	}
}
