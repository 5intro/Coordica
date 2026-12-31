package agent

import (
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
)

// LocalExecutableResolution is a node-local report. Path is private to that
// machine and must never be projected into a Center capability or log.
type LocalExecutableResolution struct {
	Path   string `json:"path,omitempty"`
	Source string `json:"source,omitempty"`
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

func (r *Registry) ResolveLocalExecutable(tool, explicit string) LocalExecutableResolution {
	def, found := r.Resolve(tool)
	if !found {
		return resolutionIssue("", "entry_not_found")
	}
	return r.resolveLocalExecutable(def, explicit)
}
func (r *Registry) resolveLocalExecutable(def Definition, explicit string) LocalExecutableResolution {
	if runtime.GOOS == "windows" && def.ID == "dsh" && r.dshDesktopCandidates != nil {
		return resolveWindowsDSHWithCandidates(explicit, r.dshDesktopCandidates)
	}
	return resolveLocalExecutable(def, explicit)
}
func resolutionIssue(source, code string) LocalExecutableResolution {
	detail := map[string]string{
		"entry_not_found":      "executable unavailable; check the CLI installation in the actual Runner startup environment",
		"explicit_unavailable": "configured executable unavailable; repair the explicit local CLI selection",
		"path_unsupported":     "CLI path or source is unsupported; select the trusted local CLI explicitly",
		"version_failed":       "CLI version command failed or returned no supported version",
		"acp_handshake_failed": "CLI version detected but ACP startup or handshake failed",
		"acp_catalog_failed":   "CLI version detected but ACP catalog verification did not complete",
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
