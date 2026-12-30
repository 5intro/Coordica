package selfupdate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReleaseCollectorRejectsMixedRevisionsPlatformsAndBuildTimes(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	rev := strings.Repeat("a", 40)
	for _, p := range []string{"linux-amd64", "darwin-arm64", "windows-amd64"} {
		if err := os.WriteFile(filepath.Join(dir, ArtifactName(p)), []byte(p), 0600); err != nil {
			t.Fatal(err)
		}
	}
	matches := func(path string) (Build, error) {
		for _, p := range []string{"linux-amd64", "darwin-arm64", "windows-amd64"} {
			if filepath.Base(path) == ArtifactName(p) {
				return Build{Commit: rev, Time: now.Add(-time.Hour), Platform: p, Clean: true}, nil
			}
		}
		panic(path)
	}
	m, err := collectReleaseArtifacts(dir, "v0.2.6", rev, "v1", now.Add(time.Hour), now, matches)
	if err != nil || len(m.Artifacts) != 3 {
		t.Fatalf("valid artifact collection: %+v %v", m, err)
	}
	for _, a := range m.Artifacts {
		if a.SHA256 != digestOf(a.Platform) {
			t.Fatalf("wrong digest %+v", a)
		}
	}
	for _, change := range []func(*Build){func(b *Build) { b.Commit = strings.Repeat("b", 40) }, func(b *Build) { b.Platform = "linux-amd64" }, func(b *Build) { b.Time = b.Time.Add(time.Second) }, func(b *Build) { b.Clean = false }} {
		_, err := collectReleaseArtifacts(dir, "v0.2.6", rev, "v1", now.Add(time.Hour), now, func(path string) (Build, error) {
			b, e := matches(path)
			if b.Platform == "darwin-arm64" {
				change(&b)
			}
			return b, e
		})
		if err == nil {
			t.Fatal("mixed build signed")
		}
	}
}
