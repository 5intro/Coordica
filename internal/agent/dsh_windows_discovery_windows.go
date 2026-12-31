//go:build windows

package agent

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"

	"golang.org/x/sys/windows/registry"
)

const dshDesktopCLI = `resources\runtime\cli\bin\dsh.cmd`
const dshDesktopOwnerKey = `Software\DeepSeekHarness\Command`

func resolveWindowsDSH(explicit string) LocalExecutableResolution {
	return resolveWindowsDSHWithCandidates(explicit, windowsDSHDesktopCandidates)
}
func resolveWindowsDSHWithCandidates(explicit string, candidates func() []string) LocalExecutableResolution {
	if explicit != "" {
		// The local operator can select an actual trusted executable outside
		// recognized automatic install locations. Never resolve a bad override
		// through PATH or silently choose a different installation.
		if !supportedDSHWindowsPath(explicit) {
			return resolutionIssue("explicit", "path_unsupported")
		}
		if !regularLocalFile(explicit) {
			return resolutionIssue("explicit", "explicit_unavailable")
		}
		return LocalExecutableResolution{Path: explicit, Source: "explicit", Code: "ready"}
	}
	// The actual Runner process's PATH/PATHEXT has priority, not registry PATH
	// or a newly launched shell. Reject an untrusted same-name match.
	p, e := exec.LookPath("dsh")
	if e == nil {
		if !supportedDSHWindowsPath(p) || !(verifiedDesktopCLI(p) || verifiedNPMCLI(p)) {
			return resolutionIssue("path", "path_unsupported")
		}
		return LocalExecutableResolution{Path: p, Source: "path", Code: "ready"}
	}
	if errors.Is(e, exec.ErrDot) {
		return resolutionIssue("path", "path_unsupported")
	}
	if !errors.Is(e, exec.ErrNotFound) {
		return resolutionIssue("path", "path_unsupported")
	}
	// Only exact documented Desktop install shapes, no recursive scans.
	for _, p := range candidates() {
		if !regularLocalFile(p) {
			continue
		}
		if !supportedDSHWindowsPath(p) || !verifiedDesktopCLI(p) {
			return resolutionIssue("desktop", "path_unsupported")
		}
		return LocalExecutableResolution{Path: p, Source: "desktop", Code: "startup_environment_stale",
			Detail: "installed Desktop CLI found outside the Runner process PATH; using the verified absolute launcher"}
	}
	return resolutionIssue("", "entry_not_found")
}
func windowsDSHDesktopCandidates() []string {
	var candidates []string
	// Official command-registration ownership value only. Do not read the
	// user's registry PATH, enumerate other installed applications or modify keys.
	if key, e := registry.OpenKey(registry.CURRENT_USER, dshDesktopOwnerKey, registry.QUERY_VALUE); e == nil {
		owned, _, err := key.GetStringValue("Directory")
		_ = key.Close()
		if err == nil && filepath.IsAbs(owned) {
			candidates = append(candidates, filepath.Join(owned, "dsh.cmd"))
		}
	}
	for _, root := range []struct{ value, relative string }{
		{os.Getenv("LOCALAPPDATA"), `Programs\DeepSeek Harness`},
		{os.Getenv("ProgramFiles"), "DeepSeek Harness"},
	} {
		if filepath.IsAbs(root.value) {
			candidates = append(candidates, filepath.Join(root.value, root.relative, dshDesktopCLI))
		}
	}
	return candidates
}
func supportedDSHWindowsPath(p string) bool {
	if len(p) < 3 || !(p[0] >= 'A' && p[0] <= 'Z' || p[0] >= 'a' && p[0] <= 'z') || p[1] != ':' || !filepath.IsAbs(p) || strings.IndexFunc(p, unicode.IsControl) >= 0 || strings.ContainsAny(p[2:], `:<>"|?`+"*") {
		return false
	}
	name := strings.ToLower(filepath.Base(p))
	ext := strings.ToLower(filepath.Ext(p))
	if name == "deepseek harness.exe" || ext != ".exe" && ext != ".cmd" && ext != ".bat" {
		return false
	}
	if (ext == ".cmd" || ext == ".bat") && strings.ContainsAny(p, `"%!^&|<>()`) {
		return false
	}
	return true
}
func regularLocalFile(path string) bool {
	info, e := os.Stat(path)
	return e == nil && info.Mode().IsRegular()
}
func canonicalChild(root, path string) bool {
	a, e := filepath.EvalSymlinks(root)
	if e != nil {
		return false
	}
	b, e := filepath.EvalSymlinks(path)
	if e != nil {
		return false
	}
	rel, e := filepath.Rel(a, b)
	return e == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
func readBoundedLocal(path string, limit int64) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("unsupported metadata")
	}
	data, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(data)) > limit {
		return nil, errors.New("unsupported metadata")
	}
	return data, nil
}
func verifiedDesktopCLI(path string) bool {
	// Four parents from bin to Desktop installation root. A path found via
	// PATH must itself match the official suffix, not merely contain it.
	root := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(path)))))
	expected := filepath.Join(root, dshDesktopCLI)
	if !strings.EqualFold(filepath.Clean(path), expected) {
		return false
	}
	exe := filepath.Join(root, "DeepSeek Harness.exe")
	asar := filepath.Join(root, "resources", "app.asar")
	if !regularLocalFile(path) || !regularLocalFile(exe) || !regularLocalFile(asar) ||
		!canonicalChild(root, path) || !canonicalChild(root, exe) || !canonicalChild(root, asar) {
		return false
	}
	raw, e := readBoundedLocal(path, 64<<10)
	if e != nil {
		return false
	}
	// Official launcher from pinned upstream desktop/cli/dsh.cmd. Validate
	// executable shape in addition to package layout, not a publisher signature.
	script := strings.ToLower(strings.ReplaceAll(string(raw), "\r\n", "\n"))
	lines := strings.Split(strings.TrimSpace(script), "\n")
	expectedLines := []string{"@echo off", "setlocal disabledelayedexpansion", `set "electron_run_as_node=1"`,
		`"%~dp0..\..\..\..\deepseek harness.exe" --expose-internals "%~dp0..\..\..\app.asar\dsh\node_modules\@deepseek-ai\dsh-desktop-host\lib\cli.js" %*`,
		"exit /b %errorlevel%"}
	if len(lines) != len(expectedLines) {
		return false
	}
	for i, line := range lines {
		if strings.TrimSpace(line) != expectedLines[i] {
			return false
		}
	}
	return true
}
func verifiedNPMCLI(path string) bool {
	// Official npm-installed CLI uses a shim adjacent to its package. Do not
	// execute an unknown dsh.exe or loose same-name script from PATH.
	name := strings.ToLower(filepath.Base(path))
	if name != "dsh.cmd" && name != "dsh.bat" {
		return false
	}
	parent := filepath.Dir(path)
	root := filepath.Join(parent, "node_modules", "@deepseek-ai", "dsh")
	manifest := filepath.Join(root, "package.json")
	if !canonicalChild(parent, path) || !canonicalChild(parent, manifest) {
		return false
	}
	raw, e := readBoundedLocal(manifest, 256<<10)
	if e != nil {
		return false
	}
	var packageInfo struct {
		Name string          `json:"name"`
		Bin  json.RawMessage `json:"bin"`
	}
	if json.Unmarshal(raw, &packageInfo) != nil || packageInfo.Name != "@deepseek-ai/dsh" {
		return false
	}
	var bin string
	if json.Unmarshal(packageInfo.Bin, &bin) != nil {
		var entries map[string]string
		if json.Unmarshal(packageInfo.Bin, &entries) != nil {
			return false
		}
		bin = entries["dsh"]
	}
	if bin == "" || filepath.IsAbs(bin) {
		return false
	}
	entry := filepath.Join(root, filepath.FromSlash(bin))
	if !canonicalChild(root, entry) || !regularLocalFile(entry) {
		return false
	}
	raw, e = readBoundedLocal(path, 64<<10)
	if e != nil {
		return false
	}
	shim := strings.ToLower(strings.ReplaceAll(string(raw), "/", `\`))
	return strings.Contains(shim, `node_modules\@deepseek-ai\dsh\`+strings.ToLower(filepath.Clean(filepath.FromSlash(bin))))
}
