package selfupdate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) ([]byte, ed25519.PublicKey, Manifest, Build, time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("fixture"))
	m := Manifest{Format: 1, Repository: Repository, Tag: "v0.2.6", Commit: strings.Repeat("b", 40), CommitTime: now.Add(-time.Hour), Expires: now.Add(24 * time.Hour), APIVersion: "v1", Artifacts: []Artifact{{Platform: "linux-amd64", Name: ArtifactName("linux-amd64"), Size: 7, SHA256: hex.EncodeToString(digest[:])}}}
	payload, _ := json.Marshal(m)
	raw, _ := json.Marshal(envelope{Payload: base64.StdEncoding.EncodeToString(payload), Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, payload))})
	b := Build{Commit: strings.Repeat("a", 40), Time: now.Add(-2 * time.Hour), Platform: "linux-amd64", Clean: true}
	return raw, pub, m, b, now
}
func TestVerifiedReleaseRequiresNewCompatibleCleanBuild(t *testing.T) {
	raw, pub, m, b, now := fixture(t)
	got, err := Verify(raw, pub, now)
	if err != nil {
		t.Fatal(err)
	}
	a, ok, err := Select(got, b, "v1")
	if err != nil || !ok || a != m.Artifacts[0] {
		t.Fatalf("unexpected offer %v %v %v", a, ok, err)
	}
	b.Commit = m.Commit
	if _, ok, err = Select(got, b, "v1"); ok || err != nil {
		t.Fatal("same source offered")
	}
	b.Commit = strings.Repeat("c", 40)
	b.Time = now
	if _, ok, err = Select(got, b, "v1"); ok || err != nil {
		t.Fatal("downgrade offered")
	}
	b.Time = now.Add(-2 * time.Hour)
	if _, ok, err = Select(got, b, "v2"); ok || err == nil {
		t.Fatal("incompatible offer")
	}
	b.Clean = false
	if _, ok, err = Select(got, b, "v1"); ok || err == nil {
		t.Fatal("dirty source offered")
	}
}
func TestRejectsUntrustedAndExpiredManifest(t *testing.T) {
	raw, pub, _, _, now := fixture(t)
	var e envelope
	_ = json.Unmarshal(raw, &e)
	payload, _ := base64.StdEncoding.DecodeString(e.Payload)
	e.Payload = base64.StdEncoding.EncodeToString(bytes.Replace(payload, []byte("v0.2.6"), []byte("v0.2.7"), 1))
	changed, _ := json.Marshal(e)
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	for _, tc := range []struct {
		raw  []byte
		key  ed25519.PublicKey
		when time.Time
	}{{changed, pub, now}, {raw, other, now}, {raw, pub, now.Add(25 * time.Hour)}, {bytes.Repeat([]byte("x"), maxManifest+1), pub, now}} {
		if _, err := Verify(tc.raw, tc.key, tc.when); err == nil {
			t.Fatal("invalid release accepted")
		}
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestCheckAndStageFixedSignedRelease(t *testing.T) {
	raw, pub, m, b, now := fixture(t)
	calls := 0
	c := Client()
	c.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		var content string
		switch r.URL.String() {
		case releaseRoot + "latest/download/" + manifestName:
			content = string(raw)
		case releaseRoot + "download/" + m.Tag + "/" + m.Artifacts[0].Name:
			content = "fixture"
		default:
			t.Fatalf("unexpected URL: %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(content)), Header: make(http.Header), Request: r}, nil
	})
	if _, _, err := Check(context.Background(), c, nil, now); err == nil || calls != 0 {
		t.Fatal("unconfigured request")
	}
	if _, _, err := Check(context.Background(), c, pub, now); err != nil {
		t.Fatal(err)
	}
	p, err := Stage(context.Background(), c, raw, pub, now, b, "v1", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(p)
	if err != nil || string(got) != "fixture" || calls != 2 {
		t.Fatalf("stage mismatch %q %v %d", got, err, calls)
	}
}
func TestCorruptArtifactLeavesNoStagedBytes(t *testing.T) {
	raw, pub, _, b, now := fixture(t)
	for _, value := range []string{"fixtur!", "short", "fixture surplus"} {
		c := Client()
		c.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(value)), Header: make(http.Header), Request: r}, nil
		})
		dir := t.TempDir()
		if _, err := Stage(context.Background(), c, raw, pub, now, b, "v1", dir); err == nil {
			t.Fatalf("accepted %q", value)
		}
		items, err := os.ReadDir(dir)
		if err != nil || len(items) != 0 {
			t.Fatalf("partial files retained: %v %v", items, err)
		}
	}
}
func TestReleaseURLRejectsForeignDestinations(t *testing.T) {
	for _, raw := range []string{"http://github.com/5intro/Coordica/releases/latest", "https://github.com/other/x/releases/latest", "https://github.com.evil/5intro/Coordica/releases/latest", "https://127.0.0.1/file", "https://user@github.com/5intro/Coordica/releases/latest", "https://github.com:444/5intro/Coordica/releases/latest"} {
		u, _ := url.Parse(raw)
		if releaseURL(u) {
			t.Fatalf("accepted %q", raw)
		}
	}
}
