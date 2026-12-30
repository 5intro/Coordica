package selfupdate

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

func TestMatchesBuildRequiresExactCleanCoordicaIdentity(t *testing.T) {
	commit := strings.Repeat("a", 40)
	at := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	valid := func() *debug.BuildInfo {
		return &debug.BuildInfo{Path: "coordica/cmd/coordica", Main: debug.Module{Path: "coordica"}, Settings: []debug.BuildSetting{
			{Key: "vcs", Value: "git"}, {Key: "vcs.revision", Value: commit}, {Key: "vcs.time", Value: at.Format(time.RFC3339)},
			{Key: "vcs.modified", Value: "false"}, {Key: "GOOS", Value: "windows"}, {Key: "GOARCH", Value: "amd64"},
		}}
	}
	if !matchesBuild(valid(), commit, at, "windows-amd64") {
		t.Fatal("exact build rejected")
	}
	for _, change := range []func(*debug.BuildInfo){
		func(b *debug.BuildInfo) { b.Path = "coordica/cmd/coordica-relay" },
		func(b *debug.BuildInfo) { b.Main.Path = "other" },
		func(b *debug.BuildInfo) { b.Settings[0].Value = "hg" },
		func(b *debug.BuildInfo) { b.Settings[1].Value = strings.Repeat("b", 40) },
		func(b *debug.BuildInfo) { b.Settings[2].Value = at.Add(time.Second).Format(time.RFC3339) },
		func(b *debug.BuildInfo) { b.Settings[3].Value = "true" },
		func(b *debug.BuildInfo) { b.Settings[4].Value = "linux" },
		func(b *debug.BuildInfo) { b.Settings[5].Value = "arm64" },
		func(b *debug.BuildInfo) { b.Settings = append(b.Settings, b.Settings[1]) },
	} {
		b := valid()
		change(b)
		if matchesBuild(b, commit, at, "windows-amd64") {
			t.Fatalf("accepted mismatched build: %+v", b)
		}
	}
}

func TestPrepareActivationRechecksOfferAndExpiration(t *testing.T) {
	raw, key, _, current, now := fixture(t)
	d := sha256.Sum256(raw)
	id := hex.EncodeToString(d[:])
	if _, err := prepareActivation(raw, key, now, current, "v1", "different", "", ""); err == nil || !strings.Contains(err.Error(), "identity changed") {
		t.Fatalf("offer check: %v", err)
	}
	if _, err := prepareActivation(raw, key, now.Add(48*time.Hour), current, "v1", id, "", ""); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expired release: %v", err)
	}
	if _, err := prepareActivation(raw, key, now, current, "v2", id, "", ""); err == nil || !strings.Contains(err.Error(), "no longer applies") {
		t.Fatalf("api mismatch: %v", err)
	}
}

// Build tiny real Go executables in a disposable Git repository, not an
// injected map. The signed bytes have matching and mismatching VCS receipts.
func TestPrepareActivationVerifiesRealExecutableWithoutStartingIt(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	cmdDir := filepath.Join(repo, "cmd", "coordica")
	if err := os.MkdirAll(cmdDir, 0700); err != nil {
		t.Fatal(err)
	}
	run := func(at time.Time, name string, args ...string) string {
		t.Helper()
		c := exec.Command(name, args...)
		c.Dir = repo
		c.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+at.Format(time.RFC3339), "GIT_COMMITTER_DATE="+at.Format(time.RFC3339))
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v: %s", name, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	at := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module coordica\n\ngo 1.26.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run(at, "git", "init", "-q")
	platform := runtime.GOOS + "-" + runtime.GOARCH
	if ArtifactName(platform) == "" {
		t.Skip("release platform not supported")
	}
	build := func(name string, at time.Time) (string, string, []byte) {
		t.Helper()
		source := "package main\nfunc main() { panic(\"" + name + " must not execute\") }\n"
		if err := os.WriteFile(filepath.Join(cmdDir, "main.go"), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		run(at, "git", "add", "go.mod", "cmd/coordica/main.go")
		run(at, "git", "-c", "user.name=Update Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", name)
		commit := run(at, "git", "rev-parse", "HEAD")
		path := filepath.Join(root, name+filepath.Ext(ArtifactName(platform)))
		run(at, "go", "build", "-buildvcs=true", "-o", path, "./cmd/coordica")
		bytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return path, commit, bytes
	}
	old, oldCommit, oldBytes := build("old", at)
	nextAt := at.Add(time.Minute)
	next, nextCommit, nextBytes := build("new", nextAt)
	key, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	current := Build{Commit: oldCommit, Time: at, Platform: platform, Clean: true}
	nextDigest := sha256.Sum256(nextBytes)
	manifest := Manifest{Format: 1, Repository: Repository, Tag: "v0.2.6", Commit: nextCommit, CommitTime: nextAt, Expires: nextAt.Add(time.Hour), APIVersion: "v1",
		Artifacts: []Artifact{{Platform: platform, Name: ArtifactName(platform), Size: int64(len(nextBytes)), SHA256: hex.EncodeToString(nextDigest[:])}}}
	preflight := func(m Manifest, installed, staged string) (preparedActivation, error) {
		payload, _ := json.Marshal(m)
		raw, _ := json.Marshal(envelope{Payload: base64.StdEncoding.EncodeToString(payload), Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(private, payload))})
		d := sha256.Sum256(raw)
		return prepareActivation(raw, key, nextAt, current, "v1", hex.EncodeToString(d[:]), installed, staged)
	}
	p, err := preflight(manifest, old, next)
	oldDigest := sha256.Sum256(oldBytes)
	if err != nil || p.incumbentSHA != hex.EncodeToString(oldDigest[:]) || p.offer.Commit != nextCommit {
		t.Fatalf("real executable rejected: %+v %v", p, err)
	}
	wrong := manifest
	wrong.Commit = strings.Repeat("c", 40)
	if _, err = preflight(wrong, old, next); err == nil || !strings.Contains(err.Error(), "build provenance") {
		t.Fatalf("signed but wrong revision accepted: %v", err)
	}
	if _, err = preflight(manifest, next, old); err == nil || !strings.Contains(err.Error(), "running build") {
		t.Fatalf("changed installed binary accepted: %v", err)
	}
	if err = os.WriteFile(next, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = preflight(manifest, old, next); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("tampered candidate accepted: %v", err)
	}
}
