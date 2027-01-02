package runner

import (
	"coordica/internal/agent"
	"coordica/internal/domain"
	"path/filepath"
	"time"
)

// The persisted file contains only finite source/version fields and timestamps.
// It is display-only, not an admission credential or stop receipt.
func (r *Runner) codexDiagnosticPath() string {
	return filepath.Join(r.config.DataDir, "codex-diagnostics.json")
}
func (r *Runner) readCodexDiagnostic() domain.NodeCodexDiagnostics {
	var d domain.NodeCodexDiagnostics
	if readJSON(r.codexDiagnosticPath(), &d) != nil {
		return domain.NodeCodexDiagnostics{}
	}
	return d
}
func (r *Runner) codexDiagnostics() *domain.NodeCodexDiagnostics {
	r.codexDiagnosticMu.Lock()
	defer r.codexDiagnosticMu.Unlock()
	d := r.readCodexDiagnostic()
	if d.Source == "" && d.DiscoveryCode == "" && d.LastDiscoveryAt == nil && len(d.Roles) == 0 {
		return nil
	}
	return &d
}
func (r *Runner) recordCodexDiscovery(c agent.Capability) {
	r.codexDiagnosticMu.Lock()
	defer r.codexDiagnosticMu.Unlock()
	d := r.readCodexDiagnostic()
	source := domain.SafeCodexSource(c.ExecutableSource)
	code := domain.SafeCodexDiscoveryCode(c.DiscoveryCode)
	cli := safeDSHVersion(c.Version)
	now := time.Now().UTC()
	changed := source != d.Source || code != d.DiscoveryCode || cli != d.CLI
	if c.Available && cli != "" && (changed || d.LastDiscoveryAt == nil || now.Sub(*d.LastDiscoveryAt) >= time.Minute) {
		d.LastDiscoveryAt = &now
		changed = true
	}
	if !changed {
		return
	}
	d.Source, d.DiscoveryCode, d.CLI = source, code, cli
	if err := writePrivateJSON(r.codexDiagnosticPath(), d); err == nil {
		r.formalRuntimeDirty.Store(true)
	}
}
func (r *Runner) recordCodexRoleSuccess(role string, diagnostic bool) {
	if role != "implement" && role != "review" {
		return
	}
	r.codexDiagnosticMu.Lock()
	defer r.codexDiagnosticMu.Unlock()
	d := r.readCodexDiagnostic()
	now := time.Now().UTC()
	i := 0
	for i < len(d.Roles) && d.Roles[i].Role != role {
		i++
	}
	if i == len(d.Roles) {
		d.Roles = append(d.Roles, domain.NodeCodexRoleHistory{Role: role})
	}
	if diagnostic {
		d.Roles[i].LastDiagnosticSuccessAt = &now
	}
	d.Roles[i].LastCommandSuccessAt = &now
	if err := writePrivateJSON(r.codexDiagnosticPath(), d); err == nil {
		r.formalRuntimeDirty.Store(true)
	}
}
