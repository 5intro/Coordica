package agent

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
)

// LocalExecutableResolution is a node-local report. Path is private to that
// machine and must never be projected into a Center capability or log.
type LocalExecutableResolution struct {
	Path           string `json:"path,omitempty"`
	Source         string `json:"source,omitempty"`
	Code           string `json:"code"`
	Detail         string `json:"detail"`
	DesktopVersion string `json:"desktop_version,omitempty"`
	Installed      bool   `json:"installed,omitempty"`
	TreeUnknown    bool   `json:"-"`
}

func (r *Registry) ResolveLocalExecutable(tool, explicit string) LocalExecutableResolution {
	def, found := r.Resolve(tool)
	if !found {
		return resolutionIssue("", "entry_not_found")
	}
	return r.resolveLocalExecutableContext(context.Background(), def, explicit, false)
}
func (r *Registry) ResolveLocalExecutableContext(ctx context.Context, tool, explicit string, fresh bool) LocalExecutableResolution {
	def, found := r.Resolve(tool)
	if !found {
		return resolutionIssue("", "entry_not_found")
	}
	return r.resolveLocalExecutableContext(ctx, def, explicit, fresh)
}
func (r *Registry) resolveLocalExecutable(def Definition, explicit string) LocalExecutableResolution {
	return r.resolveLocalExecutableContext(context.Background(), def, explicit, false)
}
func (r *Registry) resolveLocalExecutableContext(ctx context.Context, def Definition, explicit string, fresh bool) LocalExecutableResolution {
	if runtime.GOOS == "windows" && def.ID == "codex" && def.Protocol == ProtocolCodex {
		return r.resolveWindowsCodex(ctx, def, explicit, fresh)
	}
	if runtime.GOOS == "windows" && def.ID == "dsh" && r.dshDesktopCandidates != nil {
		return resolveWindowsDSHWithCandidates(explicit, r.dshDesktopCandidates)
	}
	return resolveLocalExecutable(def, explicit)
}
func resolutionIssue(source, code string) LocalExecutableResolution {
	detail := map[string]string{
		"package_query_failed":        "current-user Codex package registration unavailable; check local installation without elevation",
		"package_identity_unverified": "current Codex desktop package identity is not verified; select a trusted local installation",
		"package_identity_ambiguous":  "multiple Codex package publisher identities; select a trusted local installation",
		"package_target_unavailable":  "registered Codex desktop package has no verified CLI target",
		"script_target_unavailable":   "configured script has a missing versioned Codex target; migrate locally without bypassing script",
		"codex_source_unverified":     "PATH contains an unverified Codex entry; explicitly select a trusted standalone CLI",
		"entry_not_found":             "executable unavailable; check the CLI installation in the actual Runner startup environment",
		"explicit_unavailable":        "configured executable unavailable; repair the explicit local CLI selection",
		"path_unsupported":            "CLI path or source is unsupported; select the trusted local CLI explicitly",
		"version_failed":              "CLI version command failed or returned no supported version",
		"acp_handshake_failed":        "CLI version detected but ACP startup or handshake failed",
		"acp_catalog_failed":          "CLI version detected but ACP catalog verification did not complete",
	}[code]
	if detail == "" {
		detail = "CLI discovery incomplete"
	}
	return LocalExecutableResolution{Source: source, Code: code, Detail: detail}
}
func resolveLocalExecutable(def Definition, explicit string) LocalExecutableResolution {
	if runtime.GOOS == "windows" && def.ID == "dsh" {
		return resolveWindowsDSH(explicit)
	}
	resolve := func(name string) (string, error) {
		p, e := exec.LookPath(name)
		if e != nil {
			return "", e
		}
		return filepath.Abs(p)
	}
	if explicit != "" {
		p, e := resolve(explicit)
		if e != nil {
			return resolutionIssue("explicit", "explicit_unavailable")
		}
		return LocalExecutableResolution{Path: p, Source: "explicit", Code: "ready"}
	}
	for _, name := range def.Executables {
		if p, e := resolve(name); e == nil {
			source := "path"
			if filepath.IsAbs(name) {
				source = "desktop"
			}
			return LocalExecutableResolution{Path: p, Source: source, Code: "ready"}
		}
	}
	return resolutionIssue("", "entry_not_found")
}
func resolveExecutable(def Definition, executable string) (string, error) {
	result := resolveLocalExecutable(def, executable)
	if result.Path == "" {
		return "", errors.New(result.Detail)
	}
	return result.Path, nil
}
