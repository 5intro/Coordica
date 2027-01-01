package selfupdate

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"coordica/internal/domain"
)

const p2Revision = "0f8ac290ceca61e424ce2c38c64310b48c85a69f"

type consoleBuild struct {
	Build
	app, updater, tag string
}

func mustFixture(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fixtureBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	mustFixture(t, err)
	return data
}

// Test the actual prior release source, never an emulation of its decoding
// or platform rules. Build the unmodified updater before adding the synthetic
// app's loopback transport, fault injection and cross-platform stop signal.
func buildConsoles(t *testing.T) (consoleBuild, consoleBuild, consoleBuild) {
	t.Helper()
	root := t.TempDir()
	repo := filepath.Join(root, "build")
	source, err := filepath.Abs("../..")
	mustFixture(t, err)
	if exec.Command("git", "-C", source, "cat-file", "-e", p2Revision+"^{commit}").Run() != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("native update fixture requires the P2 commit (fetch-depth: 0)")
		}
		t.Skip("P2 source unavailable; use a full local Git checkout")
	}
	at := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	run := func(dir, name string, args ...string) string {
		t.Helper()
		c := exec.CommandContext(t.Context(), name, args...)
		c.Dir = dir
		c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
			"GIT_AUTHOR_DATE="+at.Format(time.RFC3339), "GIT_COMMITTER_DATE="+at.Format(time.RFC3339))
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("fixture %s %s: %v\n%s", name, args[0], err, out)
		}
		return strings.TrimSpace(string(out))
	}
	head := run(source, "git", "rev-parse", "HEAD")
	run(root, "git", "clone", "--quiet", "--local", "--no-hardlinks", "--no-checkout", source, repo)
	run(repo, "git", "config", "core.longpaths", "true")
	ext := filepath.Ext(ArtifactName(runtime.GOOS + "-" + runtime.GOARCH))
	build := func(rev, tag string) consoleBuild {
		t.Helper()
		b := consoleBuild{
			tag: tag, app: filepath.Join(root, tag, ArtifactName(runtime.GOOS+"-"+runtime.GOARCH)),
			updater: filepath.Join(root, tag+"-updater"+ext),
		}
		run(repo, "git", "checkout", "--quiet", "--detach", rev)
		run(repo, "go", "build", "-buildvcs=true", "-o", b.updater, "./cmd/coordica-updater")
		main := filepath.Join(repo, "cmd", "coordica", "main.go")
		raw := fixtureBytes(t, main)
		from := []byte("run(ctx, os.Args[1:])")
		if bytes.Count(raw, from) != 1 {
			t.Fatal("CLI entry point changed; refusing to run without loopback transport")
		}
		mustFixture(t, os.WriteFile(main, bytes.Replace(raw, from, []byte("run(fixtureContext(ctx), os.Args[1:])"), 1), 0600))
		mustFixture(t, os.WriteFile(filepath.Join(filepath.Dir(main), "fixture.go"), fixtureBytes(t, "testdata/console.go"), 0600))
		run(repo, "git", "add", "cmd/coordica/main.go", "cmd/coordica/fixture.go")
		run(repo, "git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", tag)
		run(repo, "go", "build", "-buildvcs=true", "-ldflags=-X coordica/internal/selfupdate.releaseTag="+tag, "-o", b.app, "./cmd/coordica")
		b.Build, err = readInstalledBuild(b.app)
		mustFixture(t, err)
		if b.Commit != run(repo, "git", "rev-parse", "HEAD") || !b.Time.Equal(at) {
			t.Fatal("wrong synthetic source identity")
		}
		t.Logf("%s native %s source %s synthetic app %s", tag, b.Platform, rev, b.Commit)
		at = at.Add(time.Second)
		return b
	}
	old := build(p2Revision, "vFixtureP2")
	current := build(head, "vFixtureA")
	next := build(head, "vFixtureB")
	return old, current, next
}

type fixtureChannel struct {
	signed    []byte
	public    ed25519.PublicKey
	env       []string
	downloads atomic.Int32
}

func newFixtureChannel(t *testing.T, b consoleBuild, windowsOnly bool) *fixtureChannel {
	t.Helper()
	seed := make([]byte, ed25519.SeedSize)
	_, err := rand.Read(seed)
	mustFixture(t, err)
	key := ed25519.NewKeyFromSeed(seed)
	now := time.Now().UTC()
	var signed []byte
	if b.Platform == "windows-amd64" {
		signed, err = SignedPlatformRelease(filepath.Dir(b.app), b.tag, b.Commit, domain.APIVersion, b.Platform, now.Add(time.Hour), now, seed)
		mustFixture(t, err)
	} else {
		// Test-only envelope for the native Unix flow or a manifest-only
		// Windows offer. Production partial signing stays Windows-only.
		platform := b.Platform
		content := []byte("never requested")
		if windowsOnly {
			platform = "windows-amd64"
		} else {
			content = fixtureBytes(t, b.app)
		}
		sum := sha256.Sum256(content)
		m := Manifest{Format: 1, Repository: Repository, Tag: b.tag, Commit: b.Commit, CommitTime: b.Time,
			Expires: now.Add(time.Hour), APIVersion: domain.APIVersion, Artifacts: []Artifact{{
				Platform: platform, Name: ArtifactName(platform), Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:]),
			}}}
		payload, err := json.Marshal(m)
		mustFixture(t, err)
		signed, err = json.Marshal(envelope{
			Payload:   base64.StdEncoding.EncodeToString(payload),
			Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, payload)),
		})
		mustFixture(t, err)
	}
	ch := &fixtureChannel{signed: signed, public: key.Public().(ed25519.PublicKey)}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + Repository + "/releases/latest/download/" + manifestName:
			_, _ = w.Write(signed)
		case "/" + Repository + "/releases/download/" + b.tag + "/" + ArtifactName(b.Platform):
			ch.downloads.Add(1)
			http.ServeFile(w, r, b.app)
		default:
			t.Errorf("unexpected release request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	ch.env = []string{
		"FIXTURE_RELEASE=" + server.Listener.Addr().String(),
		"FIXTURE_CERT=" + base64.StdEncoding.EncodeToString(server.Certificate().Raw),
		"COORDICA_UPDATE_PUBLIC_KEY=" + base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)),
	}
	return ch
}
