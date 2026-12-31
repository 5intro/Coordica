package selfupdate

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SignedRelease constructs an offline release manifest from the exact three
// raw platform artifacts. It refuses mismatched or dirty Go build provenance;
// neither this function nor its caller publishes a release or stores secrets.
func SignedRelease(dir, tag, expectedRevision, apiVersion string, expires, now time.Time, seed []byte) ([]byte, error) {
	return signedRelease(dir, tag, expectedRevision, apiVersion, "", expires, now, seed, readInstalledBuild)
}

// SignedPlatformRelease is intentionally limited to the explicitly approved
// Windows-first rollout. Normal SignedRelease still requires all three builds.
func SignedPlatformRelease(dir, tag, expectedRevision, apiVersion, platform string, expires, now time.Time, seed []byte) ([]byte, error) {
	if platform != "windows-amd64" {
		return nil, errors.New("a single-platform release requires windows-amd64")
	}
	return signedRelease(dir, tag, expectedRevision, apiVersion, platform, expires, now, seed, readInstalledBuild)
}

func signedRelease(dir, tag, expectedRevision, apiVersion, platform string, expires, now time.Time, seed []byte, read func(string) (Build, error)) ([]byte, error) {
	if len(seed) != ed25519.SeedSize || !revisionRE.MatchString(expectedRevision) {
		return nil, errors.New("release requires exact revision and a 32-byte signing seed")
	}
	m, err := collectReleaseArtifactsFor(dir, tag, expectedRevision, apiVersion, platform, expires, now, read)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	key := ed25519.NewKeyFromSeed(seed)
	raw, err := json.Marshal(envelope{Payload: base64.StdEncoding.EncodeToString(payload), Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, payload))})
	if err != nil {
		return nil, err
	}
	if _, err = Verify(raw, key.Public().(ed25519.PublicKey), now); err != nil {
		return nil, err
	}
	return raw, nil
}
func collectReleaseArtifacts(dir, tag, expectedRevision, apiVersion string, expires, now time.Time, read func(string) (Build, error)) (Manifest, error) {
	return collectReleaseArtifactsFor(dir, tag, expectedRevision, apiVersion, "", expires, now, read)
}
func collectReleaseArtifactsFor(dir, tag, expectedRevision, apiVersion, selected string, expires, now time.Time, read func(string) (Build, error)) (Manifest, error) {
	platforms := []string{"linux-amd64", "darwin-arm64", "windows-amd64"}
	if selected != "" {
		if selected != "windows-amd64" {
			return Manifest{}, errors.New("a single-platform release requires windows-amd64")
		}
		// Keep partial releases in independent artifact directories. Do not
		// quietly ignore raw files for an older or different platform commit.
		for _, p := range platforms {
			if p == selected {
				continue
			}
			if _, err := os.Lstat(filepath.Join(dir, ArtifactName(p))); !os.IsNotExist(err) {
				return Manifest{}, errors.New("single-platform release directory contains another platform artifact or cannot be verified")
			}
		}
		platforms = []string{selected}
	}
	m := Manifest{Format: 1, Repository: Repository, Tag: tag, Commit: expectedRevision, APIVersion: apiVersion, Expires: expires}
	for _, platform := range platforms {
		name := ArtifactName(platform)
		path := filepath.Join(dir, name)
		b, err := read(path)
		if err != nil || !b.Clean || b.Commit != expectedRevision || b.Platform != platform || b.Time.IsZero() {
			return Manifest{}, fmt.Errorf("%s has no matching clean build provenance", name)
		}
		if m.CommitTime.IsZero() {
			m.CommitTime = b.Time
		} else if !m.CommitTime.Equal(b.Time) {
			return Manifest{}, errors.New("release artifact commit times differ")
		}
		f, err := openRegular(path)
		if err != nil {
			return Manifest{}, err
		}
		h := sha256.New()
		n, copyErr := io.Copy(h, io.LimitReader(f, maxArtifact+1))
		closeErr := f.Close()
		if copyErr != nil || closeErr != nil || n <= 0 || n > maxArtifact {
			return Manifest{}, fmt.Errorf("invalid artifact bytes: %s", name)
		}
		// Reinspect after reading in case the trusted operator has replaced a
		// file during preparation. A true release work directory is immutable.
		after, err := read(path)
		if err != nil || !equalBuild(b, after) {
			return Manifest{}, fmt.Errorf("artifact changed during signing preparation: %s", name)
		}
		m.Artifacts = append(m.Artifacts, Artifact{Platform: platform, Name: name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))})
	}
	if err := m.validate(now); err != nil {
		return Manifest{}, err
	}
	return m, nil
}
func ReadSeed(raw []byte) ([]byte, error) {
	seed, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("signing seed must be standard Base64 of exactly 32 bytes")
	}
	return seed, nil
}
