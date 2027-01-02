//go:build windows

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"coordica/internal/process"
	"golang.org/x/sys/windows"
)

const codexPackageName = "OpenAI.Codex"
const codexPackageCLI = `app\resources\codex.exe`

// Exact package identity shape, not a loose directory or name search.
var codexPackageFullName = regexp.MustCompile(`(?i)^OpenAI\.Codex_([0-9]+\.[0-9]+\.[0-9]+\.[0-9]+)_(x64|arm64|x86)__([a-z0-9]{13})$`)
var fixedCodexExeInScript = regexp.MustCompile(`(?i)"([a-z]:\\[^"\r\n%]+\\codex\.exe)"`)

func windowsCodexPackagePath(path string) (string, bool) {
	if !filepath.IsAbs(path) {
		return "", false
	}
	path = filepath.Clean(path)
	root := filepath.Dir(filepath.Dir(filepath.Dir(path)))
	if !strings.EqualFold(filepath.Join(root, codexPackageCLI), path) || !strings.EqualFold(filepath.Base(filepath.Dir(root)), "WindowsApps") {
		return "", false
	}
	m := codexPackageFullName.FindStringSubmatch(filepath.Base(root))
	if len(m) != 4 {
		return "", false
	}
	return strings.ToLower(codexPackageName + "_" + m[3]), true
}

func queryWindowsCodexPackages(ctx context.Context) codexPackageObservation {
	// Fixed OS PowerShell path and a fixed current-user, exact-name query.
	// No elevation, registry writes, package installation or PATH lookup.
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return codexPackageObservation{code: "package_query_failed"}
	}
	powershell := filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe")
	if !regularLocalFile(powershell) {
		return codexPackageObservation{code: "package_query_failed"}
	}
	const script = `$ErrorActionPreference='Stop'; [Console]::OutputEncoding=New-Object System.Text.UTF8Encoding($false); $p=@(Get-AppxPackage -Name OpenAI.Codex -PackageTypeFilter Main | ForEach-Object { [pscustomobject]@{Name=$_.Name;PackageFullName=$_.PackageFullName;PackageFamilyName=$_.PackageFamilyName;InstallLocation=$_.InstallLocation;Version=$_.Version.ToString();Architecture=$_.Architecture.ToString();SignatureKind=$_.SignatureKind.ToString();Status=$_.Status.ToString();IsDevelopmentMode=$_.IsDevelopmentMode;IsFramework=$_.IsFramework;IsResourcePackage=$_.IsResourcePackage} }); ConvertTo-Json -Compress -InputObject $p`
	queryCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	raw, st, err := process.Collect(queryCtx, process.Spec{Executable: powershell, Args: []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script}, Env: developmentEnv()}, 32<<10)
	if errors.Is(err, process.ErrTreeNotStopped) || !st.TreeStopped && st.ExitCode != -1 {
		return codexPackageObservation{code: "package_query_failed", treeUnknown: true}
	}
	if err != nil || st.ExitCode != 0 || !st.TreeStopped {
		return codexPackageObservation{code: "package_query_failed"}
	}
	var rows []codexAppxPackage
	if json.Unmarshal(raw, &rows) != nil || len(rows) > 32 {
		return codexPackageObservation{code: "package_query_failed"}
	}
	return codexPackageObservation{packages: rows}
}

func codexPackageVersion(s string) ([4]uint64, bool) {
	var out [4]uint64
	a := strings.Split(s, ".")
	if len(a) != 4 {
		return out, false
	}
	for i, p := range a {
		v, e := strconv.ParseUint(p, 10, 16)
		if e != nil {
			return out, false
		}
		out[i] = v
	}
	return out, true
}
func greaterPackageVersion(a, b [4]uint64) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func selectCodexPackage(rows []codexAppxPackage, family string) LocalExecutableResolution {
	// Store registration constrains the exact name to the publisher's Store
	// identity; a legacy selected version also pins its publisher family.
	// Do not elect an old directory that merely remains on disk.
	var best codexAppxPackage
	var bestVersion [4]uint64
	seenFamily := ""
	for _, p := range rows {
		if !strings.EqualFold(p.Name, codexPackageName) || p.IsDevelopmentMode || p.IsFramework || p.IsResourcePackage || !strings.EqualFold(p.SignatureKind, "Store") || !strings.EqualFold(p.Status, "Ok") {
			continue
		}
		m := codexPackageFullName.FindStringSubmatch(p.PackageFullName)
		if len(m) != 4 || !strings.EqualFold(p.PackageFamilyName, codexPackageName+"_"+m[3]) || m[1] != p.Version || !strings.EqualFold(p.Architecture, m[2]) {
			continue
		}
		if runtime.GOARCH == "amd64" && !strings.EqualFold(m[2], "x64") || runtime.GOARCH == "arm64" && !strings.EqualFold(m[2], "arm64") || runtime.GOARCH == "386" && !strings.EqualFold(m[2], "x86") {
			continue
		}
		fam := strings.ToLower(p.PackageFamilyName)
		if family != "" && fam != family {
			continue
		}
		if seenFamily != "" && seenFamily != fam {
			return resolutionIssue("appx_store", "package_identity_ambiguous")
		}
		seenFamily = fam
		version, ok := codexPackageVersion(p.Version)
		if !ok {
			continue
		}
		if !filepath.IsAbs(p.InstallLocation) || !strings.EqualFold(filepath.Base(filepath.Clean(p.InstallLocation)), p.PackageFullName) || !strings.EqualFold(filepath.Base(filepath.Dir(filepath.Clean(p.InstallLocation))), "WindowsApps") {
			continue
		}
		if best.PackageFullName == "" || greaterPackageVersion(version, bestVersion) {
			best, bestVersion = p, version
		}
	}
	if best.PackageFullName == "" {
		if len(rows) > 0 || family != "" {
			return resolutionIssue("appx_store", "package_identity_unverified")
		}
		return resolutionIssue("", "entry_not_found")
	}
	path := filepath.Join(best.InstallLocation, codexPackageCLI)
	if !regularLocalFile(path) || !canonicalChild(best.InstallLocation, path) {
		v := resolutionIssue("appx_store", "package_target_unavailable")
		v.Installed = true
		return v
	}
	return LocalExecutableResolution{Path: path, Source: "appx_store", Code: "ready", DesktopVersion: best.Version, Installed: true}
}

func fixedCodexScriptTargetMissing(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".cmd" && ext != ".bat" {
		return false
	}
	raw, err := readBoundedLocal(path, 64<<10)
	if err != nil {
		return false
	}
	// Do not interpret or rewrite shell code. Only warn for an exact quoted
	// versioned desktop executable literal whose original target is absent.
	for _, m := range fixedCodexExeInScript.FindAllStringSubmatch(string(raw), 8) {
		if len(m) == 2 {
			if _, ok := windowsCodexPackagePath(m[1]); ok && !regularLocalFile(m[1]) {
				return true
			}
		}
	}
	return false
}

func (r *Registry) resolveWindowsCodex(ctx context.Context, def Definition, explicit string, fresh bool) LocalExecutableResolution {
	if explicit == "" && len(def.Executables) > 0 && filepath.IsAbs(def.Executables[0]) {
		explicit = def.Executables[0]
	}
	family, migrated := windowsCodexPackagePath(explicit)
	if explicit != "" && !migrated {
		// A trusted local selection is never silently bypassed or rewritten.
		p, err := exec.LookPath(explicit)
		if err != nil {
			return resolutionIssue("explicit", "explicit_unavailable")
		}
		p, err = filepath.Abs(p)
		if err != nil {
			return resolutionIssue("explicit", "path_unsupported")
		}
		if fixedCodexScriptTargetMissing(p) {
			v := resolutionIssue("explicit", "script_target_unavailable")
			v.Installed = true
			return v
		}
		return LocalExecutableResolution{Path: p, Source: "explicit", Code: "ready", Installed: true}
	}
	observation := r.codexPackages(ctx, fresh)
	if observation.code != "" {
		v := resolutionIssue("appx_store", observation.code)
		v.TreeUnknown = observation.treeUnknown
		return v
	}
	picked := selectCodexPackage(observation.packages, family)
	if picked.Code == "package_target_unavailable" && !fresh && !observation.treeUnknown {
		observation = r.codexPackages(ctx, true)
		if observation.code != "" {
			v := resolutionIssue("appx_store", observation.code)
			v.TreeUnknown = observation.treeUnknown
			return v
		}
		picked = selectCodexPackage(observation.packages, family)
	}
	if picked.Path != "" || migrated || picked.Code != "entry_not_found" {
		return picked
	}
	// No registered desktop package: a signed, independently installed
	// native CLI is eligible. Never reuse stale WindowsApps PATH entries.
	// Other launchers require a trusted explicit selection.
	if p, e := exec.LookPath("codex"); e == nil || errors.Is(e, exec.ErrDot) {
		if e == nil {
			p, _ = filepath.Abs(p)
			if standaloneCodexPath(p) {
				sig := verifyStandaloneCodexSignature(ctx, p)
				if sig == "trusted" {
					return LocalExecutableResolution{Path: p, Source: "signed_path", Code: "ready", Installed: true}
				}
				if sig == "stop_unknown" {
					v := resolutionIssue("signed_path", "codex_source_unverified")
					v.TreeUnknown = true
					v.Installed = true
					return v
				}
			}
		}
		v := resolutionIssue("path", "codex_source_unverified")
		v.Installed = e == nil && p != ""
		return v
	}
	return picked
}

// An old Store executable may remain Authenticode-valid after its package
// registration is removed. Never treat an orphaned WindowsApps binary or
// alias into that tree as a standalone CLI. The registered package path is
// the only automatic Store source.
func standaloneCodexPath(path string) bool {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Base(path), "codex.exe") || !regularLocalFile(path) {
		return false
	}
	inWindowsApps := func(p string) bool {
		for _, part := range strings.Split(filepath.Clean(p), string(filepath.Separator)) {
			if strings.EqualFold(part, "WindowsApps") {
				return true
			}
		}
		return false
	}
	resolved, err := filepath.EvalSymlinks(path)
	return err == nil && !inWindowsApps(path) && !inWindowsApps(resolved)
}

// Only a native executable with a successful Windows trust check and a
// recognized publisher may be autodiscovered outside the Store. An unsigned
// npm shim or custom program requires the user's explicit local selection.
func verifyStandaloneCodexSignature(ctx context.Context, path string) string {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return "unverified"
	}
	ps := filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe")
	if !regularLocalFile(ps) {
		return "unverified"
	}
	const script = `$ErrorActionPreference='Stop'; [Console]::OutputEncoding=New-Object System.Text.UTF8Encoding($false); $sig=Get-AuthenticodeSignature -LiteralPath $env:COORDICA_CODEX_VERIFY_PATH; if ($sig.Status -eq 'Valid' -and $sig.SignerCertificate) { $sig.SignerCertificate.GetNameInfo([System.Security.Cryptography.X509Certificates.X509NameType]::SimpleName,$false) }`
	// Pass the exact path through a child-only variable, never shell syntax.
	env := append(developmentEnv(), "COORDICA_CODEX_VERIFY_PATH="+path)
	c, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	raw, st, err := process.Collect(c, process.Spec{Executable: ps, Args: []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script}, Env: env}, 2048)
	if errors.Is(err, process.ErrTreeNotStopped) {
		return "stop_unknown"
	}
	if err != nil || !st.TreeStopped || st.ExitCode != 0 {
		return "unverified"
	}
	switch strings.ToLower(strings.TrimSpace(string(raw))) {
	case "openai, l.l.c.", "openai, llc", "openai opco, llc":
		return "trusted"
	}
	return "unverified"
}
