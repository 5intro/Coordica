package selfupdate

import (
	"coordica/internal/domain"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"time"
)

// VerifyHistoricalSource proves the incumbent bytes from an authentic original
// signed release. Expiry is ignored ONLY as historical identity; this function
// cannot select or authorize an install. New offers still use Verify(now).
func verifyHistoricalSource(raw []byte, key ed25519.PublicKey, now time.Time, source string) (Build, Artifact, error) {
	var b Build
	var a Artifact
	if len(key) != ed25519.PublicKeySize || len(raw) == 0 || len(raw) > maxManifest {
		return b, a, ErrReleaseMetadata
	}
	var e envelope
	if strict(raw, &e) != nil {
		return b, a, ErrReleaseMetadata
	}
	payload, pErr := base64.StdEncoding.Strict().DecodeString(e.Payload)
	signature, sErr := base64.StdEncoding.Strict().DecodeString(e.Signature)
	if pErr != nil || sErr != nil || !ed25519.Verify(key, payload, signature) {
		return b, a, ErrReleaseSignature
	}
	var m Manifest
	if strict(payload, &m) != nil || m.CommitTime.After(now) || m.APIVersion != domain.APIVersion || m.validate(m.CommitTime) != nil {
		return b, a, ErrReleaseMetadata
	}
	// These exact historically released source builds have been reviewed for
	// the dedicated supervisor locks and Windows kill-on-job-close semantics.
	switch m.Commit {
	case "76144688cb462044c5f3c3b410e4734a048faf69", "7afa754c3b20220d26e979e44f0b4b269477d544":
	default:
		return b, a, errors.New("source release is not supported by offline maintenance")
	}
	found := false
	for _, x := range m.Artifacts {
		if x.Platform == "windows-amd64" {
			a = x
			found = true
			break
		}
	}
	if !found {
		return b, a, ErrPlatformUnpublished
	}
	in, err := openRegular(source)
	if err != nil {
		return b, a, err
	}
	err = verifyArtifact(in, io.Discard, a)
	err = errors.Join(err, in.Close())
	if err != nil {
		return b, a, errors.New("incumbent differs from original signed artifact")
	}
	b, err = readInstalledBuild(source)
	if err != nil || b.Commit != m.Commit || !b.Time.Equal(m.CommitTime) || b.Platform != a.Platform {
		return Build{}, Artifact{}, errors.New("incumbent build provenance mismatch")
	}
	b.Tag = m.Tag
	return b, a, nil
}
func readSignedEnvelope(path string) ([]byte, error) {
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxManifest {
		return nil, errors.New("signed manifest file unavailable")
	}
	f, e := openRegular(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, maxManifest+1))
	if e != nil || len(b) > maxManifest {
		return nil, ErrReleaseMetadata
	}
	return b, nil
}
