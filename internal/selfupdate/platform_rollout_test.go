package selfupdate

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestExplicitWindowsOnlySignedReleaseAndExactSelection(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	rev := strings.Repeat("c", 40)
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ArtifactName("windows-amd64"))
	if err := os.WriteFile(path, []byte("synthetic windows artifact"), 0600); err != nil {
		t.Fatal(err)
	}
	read := func(path string) (Build, error) {
		return Build{Commit: rev, Time: now.Add(-time.Hour), Platform: "windows-amd64", Clean: true}, nil
	}
	for _, platform := range []string{"", "darwin-arm64", "linux-amd64", "unsupported"} {
		if _, err := signedRelease(dir, "v0.2.7-windows", rev, "v1", platform, now.Add(time.Hour), now, seed, read); err == nil {
			t.Fatalf("unexpected partial release for %q", platform)
		}
	}
	for _, check := range []func(*Build){
		func(b *Build) { b.Commit = strings.Repeat("d", 40) },
		func(b *Build) { b.Clean = false },
		func(b *Build) { b.Platform = "linux-amd64" },
		func(b *Build) { b.Time = time.Time{} },
	} {
		if _, err := signedRelease(dir, "v0.2.7-windows", rev, "v1", "windows-amd64", now.Add(time.Hour), now, seed, func(p string) (Build, error) { b, _ := read(p); check(&b); return b, nil }); err == nil {
			t.Fatal("invalid clean build proof accepted")
		}
	}
	foreign := filepath.Join(dir, ArtifactName("darwin-arm64"))
	if err := os.WriteFile(foreign, []byte("older artifact"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := signedRelease(dir, "v0.2.7-windows", rev, "v1", "windows-amd64", now.Add(time.Hour), now, seed, read); err == nil {
		t.Fatal("ignored another platform artifact")
	}
	if err := os.Remove(foreign); err != nil {
		t.Fatal(err)
	}
	raw, err := signedRelease(dir, "v0.2.7-windows", rev, "v1", "windows-amd64", now.Add(time.Hour), now, seed, read)
	if err != nil {
		t.Fatal(err)
	}
	pub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	manifest, err := Verify(raw, pub, now)
	if err != nil || len(manifest.Artifacts) != 1 || manifest.Artifacts[0].Platform != "windows-amd64" || manifest.Commit != rev {
		t.Fatalf("%+v %v", manifest, err)
	}
	for _, platform := range []string{"linux-amd64", "darwin-arm64", "windows-amd64"} {
		b := Build{Commit: strings.Repeat("a", 40), Time: now.Add(-2 * time.Hour), Platform: platform, Clean: true}
		a, ok, err := Select(manifest, b, "v1")
		if platform == "windows-amd64" {
			if err != nil || !ok || a != manifest.Artifacts[0] {
				t.Fatalf("windows offer %+v %v %v", a, ok, err)
			}
			continue
		}
		if ok || !errors.Is(err, ErrPlatformUnpublished) {
			t.Fatalf("%s selected: %+v %v %v", platform, a, ok, err)
		}
		var calls atomic.Int32
		client := Client()
		client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			if r.URL.String() != releaseRoot+"latest/download/"+manifestName {
				t.Error("requested incompatible artifact")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw))), Header: make(http.Header), Request: r}, nil
		})
		m := newManager(t.Context(), client, pub, b, "v1", t.TempDir(), func() time.Time { return now })
		status := awaitState(t, m, "unavailable")
		if status.FailureCode != "platform_unpublished" || status.Offer != nil || !strings.Contains(status.Message, "暂未发布本平台") || calls.Load() != 1 {
			t.Fatalf("wrong platform status %+v; calls=%d", status, calls.Load())
		}
		if _, err = Stage(t.Context(), client, raw, pub, now, b, "v1", t.TempDir()); !errors.Is(err, ErrPlatformUnpublished) || calls.Load() != 1 {
			t.Fatalf("foreign stage was not rejected before download: %v", err)
		}
		b.Commit = manifest.Commit
		if _, ok, err = Select(manifest, b, "v1"); ok || !errors.Is(err, ErrPlatformUnpublished) {
			t.Fatal("same commit but wrong platform reported as current")
		}
	}
}
