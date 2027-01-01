package selfupdate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"runtime/debug"
	"testing"
)

func TestMaintenanceParentArgumentsBindExactOldConfiguration(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "coordica.exe")
	data := filepath.Join(dir, "center")
	original := []string{"--listen", "127.0.0.1:12345", "--local-development=false"}
	args := append([]string{"--target", target, "--data", data, "--role", "serve", "--"}, original...)
	if !verifyParentArgs(args, target, data, original) {
		t.Fatal("exact original supervised flags rejected")
	}
	for _, v := range []struct {
		target, data string
		flags        []string
	}{{target, filepath.Join(dir, "different"), original}, {filepath.Join(dir, "different.exe"), data, original}, {target, data, []string{"--listen", "127.0.0.1:4000"}}, {target, data, nil}} {
		if verifyParentArgs(args, v.target, v.data, v.flags) {
			t.Fatal("unbound original launch accepted")
		}
	}
}
func TestMaintenanceStopProofRejectsPIDReuseAndOtherMatchingImage(t *testing.T) {
	tests := [][]maintenanceProcess{{{pid: 10, name: "different.exe"}}, {{pid: 12, parent: 10, name: "child.exe"}}, {{pid: 12, name: "Coordica.exe"}}}
	for _, p := range tests {
		if verifyMaintenanceProcesses(p, "coordica.exe", 99, []int{10}) == nil {
			t.Fatal("ambiguous process accepted")
		}
	}
	if e := verifyMaintenanceProcesses([]maintenanceProcess{{pid: 99, name: "coordica.exe"}, {pid: 80, name: "different.exe"}}, "coordica.exe", 99, []int{10}); e != nil {
		t.Fatal(e)
	}
}

func TestMaintenanceLegacySupervisorRecipeAndByteIdentity(t *testing.T) {
	meta := func(r supervisorRecipe) *debug.BuildInfo {
		info := &debug.BuildInfo{GoVersion: "go1.27.2", Path: "coordica/cmd/coordica-updater", Main: debug.Module{Path: "coordica", Version: r.moduleVersion}}
		for k, v := range map[string]string{"vcs.revision": r.commit, "vcs.time": r.commitTime, "vcs.modified": "false", "GOOS": "windows", "GOARCH": "amd64", "GOAMD64": "v1", "CGO_ENABLED": "0", "-trimpath": "true"} {
			info.Settings = append(info.Settings, debug.BuildSetting{Key: k, Value: v})
		}
		return info
	}
	h, p32, p34, shallow := legacySupervisorRecipes[0], legacySupervisorRecipes[1], legacySupervisorRecipes[2], legacySupervisorRecipes[3]
	for _, tc := range []struct {
		r      supervisorRecipe
		source string
		want   bool
	}{{h, p32.commit, true}, {shallow, p32.commit, true}, {p32, p32.commit, true}, {p34, p34.commit, true}, {h, p34.commit, false}, {shallow, p34.commit, false}, {p34, p32.commit, false}, {supervisorRecipe{commit: "unknown"}, p32.commit, false}} {
		selected, e := selectSupervisorRecipe(meta(tc.r), Build{Platform: "windows-amd64", Commit: tc.source})
		if (e == nil) != tc.want || (tc.want && selected.sha != tc.r.sha) {
			t.Fatalf("unexpected trust decision: %v", e)
		}
	}
	if h.commit != shallow.commit || h.sha == shallow.sha || h.size != shallow.size || h.moduleVersion == shallow.moduleVersion {
		t.Fatal("historical recipes must remain distinct")
	}
	unknown := meta(h)
	unknown.Main.Version = "v0.0.0-unsupported"
	if _, e := selectSupervisorRecipe(unknown, Build{Platform: "windows-amd64", Commit: p32.commit}); e == nil || e.Error() != "legacy_supervisor_digest_mismatch" {
		t.Fatalf("unknown module variant: %v", e)
	}
	// An asserted matching shallow pseudo-version is not authorization.
	if verifyPinnedSupervisorBytes(bytes.NewReader(make([]byte, shallow.size)), shallow) == nil {
		t.Fatal("same-size untrusted bytes accepted")
	}
	wrong := meta(h)
	wrong.GoVersion = "go1.26.0"
	if _, e := selectSupervisorRecipe(wrong, Build{Platform: "windows-amd64", Commit: p32.commit}); e == nil {
		t.Fatal("different unpinned recipe accepted")
	}
	// Clean build metadata alone is insufficient, even for an allowed revision.
	if e := verifyPinnedSupervisorBytes(bytes.NewReader([]byte("untrusted")), h); e == nil {
		t.Fatal("unknown bytes accepted")
	}
	b := []byte("isolated known fixture")
	hash := sha256.Sum256(b)
	recipe := supervisorRecipe{sha: hex.EncodeToString(hash[:]), size: int64(len(b))}
	if e := verifyPinnedSupervisorBytes(bytes.NewReader(b), recipe); e != nil {
		t.Fatal(e)
	}
	altered := bytes.Clone(b)
	altered[0] ^= 1
	for _, v := range [][]byte{altered, b[:len(b)-1], append(bytes.Clone(b), 0)} {
		if verifyPinnedSupervisorBytes(bytes.NewReader(v), recipe) == nil {
			t.Fatal("altered/truncated/appended bytes accepted")
		}
	}
}
func TestMaintenanceSupervisorConfirmationBindsParentIdentity(t *testing.T) {
	original := supervisorConfirmationBinding("parent.exe", "abc", 12, 34, 56, []string{"parent.exe", "arg"})
	for _, v := range []string{
		supervisorConfirmationBinding("other.exe", "abc", 12, 34, 56, []string{"parent.exe", "arg"}),
		supervisorConfirmationBinding("parent.exe", "def", 12, 34, 56, []string{"parent.exe", "arg"}),
		supervisorConfirmationBinding("parent.exe", "abc", 13, 34, 56, []string{"parent.exe", "arg"}),
		supervisorConfirmationBinding("parent.exe", "abc", 12, 35, 56, []string{"parent.exe", "arg"}),
		supervisorConfirmationBinding("parent.exe", "abc", 12, 34, 57, []string{"parent.exe", "arg"}),
		supervisorConfirmationBinding("parent.exe", "abc", 12, 34, 56, []string{"parent.exe", "other"}),
	} {
		if v == original {
			t.Fatal("changed parent accepted")
		}
	}
}
func TestMaintenanceLegacyLaunchDiagnosticsSpecific(t *testing.T) {
	for _, name := range []string{"legacy_child_identity_unverified", "legacy_parent_identity_unverified", "legacy_supervisor_path_unverified", "legacy_supervisor_build_unknown", "legacy_supervisor_digest_mismatch", "legacy_supervisor_arguments_mismatch", "legacy_process_not_live"} {
		code, message, action := legacyLaunchIssue(launchError(name))
		if code != name || message == "" || action == "" {
			t.Fatalf("missing diagnostic %s", name)
		}
	}
}
