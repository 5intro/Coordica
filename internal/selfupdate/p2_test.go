package selfupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"coordica/internal/localfile"
)

func TestOfficialReleaseKeyDefaultAndInvalidOverride(t *testing.T) {
	t.Setenv("COORDICA_UPDATE_PUBLIC_KEY", "")
	if err := os.Unsetenv("COORDICA_UPDATE_PUBLIC_KEY"); err != nil {
		t.Fatal(err)
	}
	builtin, _ := base64.StdEncoding.DecodeString(officialReleasePublicKey)
	if string(ConfiguredKey()) != string(builtin) || len(builtin) != ed25519.PublicKeySize {
		t.Fatal("missing embedded publisher key")
	}
	// A malformed explicit key never silently falls back.
	for _, value := range []string{"", "not-a-key"} {
		t.Setenv("COORDICA_UPDATE_PUBLIC_KEY", value)
		if ConfiguredKey() != nil {
			t.Fatal("accepted invalid override")
		}
	}
	t.Setenv("COORDICA_UPDATE_PUBLIC_KEY", officialReleasePublicKey)
	if string(ConfiguredKey()) != string(builtin) {
		t.Fatal("existing supervisor configuration incompatible")
	}
}

func TestReleaseFailureCategoriesDoNotLeakPrivateDetails(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{ErrUnpublished, "unpublished"}, {ErrReleaseSignature, "signature"}, {ErrReleaseMetadata, "manifest"},
		{x509.UnknownAuthorityError{}, "tls"}, {context.DeadlineExceeded, "timeout"},
		{&net.DNSError{Err: "secret proxy credential fixture", Name: "private.invalid"}, "network"}, {errors.New("secret private path"), "release_unavailable"},
	} {
		code, msg := classifyReleaseFailure(tc.err)
		if code != tc.want || strings.Contains(msg, "secret") || strings.Contains(msg, "private.invalid") {
			t.Fatal(code, msg)
		}
	}
}

func TestOrdinaryStagedRefreshPreservesPreviousUntilNextVerified(t *testing.T) {
	_, _, original, b, now := fixture(t)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	makeRelease := func(tag, commit, body string) []byte {
		m := original
		m.Tag, m.Commit = tag, strings.Repeat(commit, 40)
		digest := sha256.Sum256([]byte(body))
		m.Artifacts = []Artifact{{Platform: b.Platform, Name: ArtifactName(b.Platform), Size: int64(len(body)), SHA256: hex.EncodeToString(digest[:])}}
		raw, _ := json.Marshal(m)
		wide, _ := json.Marshal(envelope{Payload: base64.StdEncoding.EncodeToString(raw), Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))})
		return wide
	}
	rb, rc := makeRelease("vB", "b", "body-B"), makeRelease("vC", "c", "body-C")
	var latest atomic.Int32
	var bad atomic.Bool
	c := Client()
	c.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		content := string(rb)
		code := 200
		if strings.Contains(r.URL.Path, "latest/download") {
			if latest.Load() == 1 {
				content = string(rc)
			}
			if latest.Load() == 2 {
				code = 404
			}
		} else if strings.Contains(r.URL.Path, "/vB/") {
			content = "body-B"
		} else {
			content = "body-C"
			if bad.Load() {
				content = "broken"
			}
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(content)), Header: make(http.Header), Request: r}, nil
	})
	dir := t.TempDir()
	var offset atomic.Int64
	m := newManager(t.Context(), c, pub, b, "v1", dir, func() time.Time { return now.Add(time.Duration(offset.Load()) * time.Second) })
	s := awaitState(t, m, "available")
	if _, err = m.StartStage(s.Offer.ID); err != nil {
		t.Fatal(err)
	}
	s = awaitState(t, m, "staged")
	old := s.Offer.ID
	latest.Store(2)
	offset.Add(16)
	m.Refresh()
	s = awaitState(t, m, "staged")
	if s.Offer.ID != old || s.FailureCode != "unpublished" {
		t.Fatal(s)
	}
	latest.Store(1)
	offset.Add(16)
	m.Refresh()
	s = awaitState(t, m, "available")
	if s.StagedOffer.ID != old || s.Offer.ID == old {
		t.Fatal(s)
	}
	bad.Store(true)
	if _, err = m.StartStage(s.Offer.ID); err != nil {
		t.Fatal(err)
	}
	s = awaitState(t, m, "staged")
	if s.Offer.ID != old {
		t.Fatal(s)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatal("lost or duplicated staged artifact", entries)
	}
	bad.Store(false)
	offset.Add(16)
	m.Refresh()
	s = awaitState(t, m, "available")
	if _, err = m.StartStage(s.Offer.ID); err != nil {
		t.Fatal(err)
	}
	s = awaitState(t, m, "staged")
	if s.Offer.Tag != "vC" || s.StagedOffer.Tag != "vC" {
		t.Fatal(s)
	}
	entries, _ = os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatal("obsolete staged artifact retained", entries)
	}
	body, _ := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if string(body) != "body-C" {
		t.Fatal("bad replacement")
	}
}

func TestPrivateDataBackupAndRestoreKeepsFileProtected(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	if err := os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(data, "relay.json")
	if err := localfile.WritePrivate(path, []byte("synthetic credential")); err != nil {
		t.Fatal(err)
	}
	backup, err := backupStoppedData(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if err = localfile.CheckPrivate(filepath.Join(backup, "data", "relay.json")); err != nil {
		t.Fatal(err)
	}
	_, digest, err := readBackupManifest(backup)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = recoverStoppedData(t.Context(), data, backup, digest); err != nil {
		t.Fatal(err)
	}
	if err = localfile.CheckPrivate(path); err != nil {
		t.Fatal(err)
	}
	content, _ := os.ReadFile(path)
	if string(content) != "synthetic credential" {
		t.Fatal("wrong restored bytes")
	}
}

func TestRestartConfirmationRequiresExactHandoffAndRead(t *testing.T) {
	raw, pub, manifest, b, now := fixture(t)
	c := Client()
	c.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		body := string(raw)
		if strings.Contains(r.URL.Path, "/"+manifest.Tag+"/") {
			body = "fixture"
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), Request: r}, nil
	})
	m := newManager(t.Context(), c, pub, b, "v1", t.TempDir(), func() time.Time { return now })
	allowed := make(chan struct{})
	confirmed := make(chan struct{})
	m.EnableActivation(func(id string, _ []byte, _ string) error {
		<-allowed
		m.MarkRestarting("wrong")
		m.MarkRestarting(id)
		close(confirmed)
		return nil
	})
	s := awaitState(t, m, "available")
	if _, err := m.StartStage(s.Offer.ID); err != nil {
		t.Fatal(err)
	}
	s = awaitState(t, m, "activating")
	if s.RestartConfirmed {
		t.Fatal("unconfirmed handoff marked restarting")
	}
	close(allowed)
	deadline := time.Now().Add(time.Second)
	for {
		s = m.Status()
		if s.RestartConfirmed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no restart confirmation")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-confirmed:
	case <-time.After(time.Second):
		t.Fatal("read receipt did not release restart")
	}
}
