package selfupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"os"
	"regexp"
	"time"

	"coordica/internal/domain"
)

// Only a numeric published version tag warrants a network lookup. A source
// build or synthetic/nonrelease label still reports its local executable.
var publishedRuntimeTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$`)

// RuntimeReport is read-only, and never changes the configured update trust or
// accepts new keys. Fetch only the exact tag of this running executable.
func RuntimeReport(ctx context.Context) domain.NodeRuntimeReport {
	b := CurrentBuild()
	out := domain.NodeRuntimeReport{Identity: domain.NodeRuntimeIdentity{Tag: b.Tag, Commit: b.Commit, Platform: b.Platform, Clean: b.Clean}}
	file, err := os.Executable()
	if err != nil {
		return out
	}
	f, err := openRegular(file)
	if err != nil {
		return out
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxArtifact+1))
	closeErr := f.Close()
	if err != nil || closeErr != nil || n <= 0 || n > maxArtifact {
		return out
	}
	out.Identity.SHA256 = hex.EncodeToString(h.Sum(nil))
	out.Identity.Size = n
	if !b.Clean || !tagRE.MatchString(b.Tag) || !publishedRuntimeTag.MatchString(b.Tag) {
		return out
	}
	client := Client()
	defer client.CloseIdleConnections()
	resp, err := request(ctx, client, releaseRoot+"download/"+b.Tag+"/"+manifestName)
	if err != nil {
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return out
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxManifest+1))
	if err == nil && len(raw) <= maxManifest {
		out.Manifest = string(raw)
	}
	return out
}

func ValidateRuntimeReport(report domain.NodeRuntimeReport, now time.Time) (domain.NodeRuntimeIdentity, bool) {
	key, _ := base64.StdEncoding.Strict().DecodeString(officialReleasePublicKey)
	return validateRuntimeReport(report, now, ed25519.PublicKey(key))
}
func validateRuntimeReport(report domain.NodeRuntimeReport, now time.Time, key ed25519.PublicKey) (domain.NodeRuntimeIdentity, bool) {
	v := report.Identity
	if ArtifactName(v.Platform) == "" || v.Commit != "" && !revisionRE.MatchString(v.Commit) || v.Tag != "" && !tagRE.MatchString(v.Tag) || v.SHA256 != "" && !digestRE.MatchString(v.SHA256) || v.Size < 0 || v.Size > maxArtifact || v.SHA256 == "" && v.Size != 0 || v.SHA256 != "" && v.Size == 0 || len(report.Manifest) > maxManifest {
		return domain.NodeRuntimeIdentity{}, false
	}
	v.ObservedAt = now
	v.SignatureMatch = "unverified"
	if !v.Clean || v.Tag == "" || v.Commit == "" {
		v.SignatureMatch = "source_or_unknown"
		return v, true
	}
	if len(report.Manifest) == 0 {
		return v, true
	}
	if len(key) != ed25519.PublicKeySize {
		return v, true
	}
	// Historical matching checks the original signature and metadata at
	// its signed commit time. It cannot authorize an update or installation.
	var e envelope
	if strict([]byte(report.Manifest), &e) != nil {
		v.SignatureMatch = "invalid_manifest"
		return v, true
	}
	payload, pErr := base64.StdEncoding.Strict().DecodeString(e.Payload)
	sig, sErr := base64.StdEncoding.Strict().DecodeString(e.Signature)
	var m Manifest
	if pErr != nil || sErr != nil || !ed25519.Verify(key, payload, sig) || strict(payload, &m) != nil || m.CommitTime.After(now) || m.validate(m.CommitTime) != nil || m.APIVersion != domain.APIVersion {
		v.SignatureMatch = "invalid_manifest"
		return v, true
	}
	if m.Tag != v.Tag || m.Commit != v.Commit {
		v.SignatureMatch = "mismatch"
		return v, true
	}
	for _, a := range m.Artifacts {
		if a.Platform == v.Platform {
			v.SignatureMatch = "mismatch"
			if a.Size == v.Size && a.SHA256 == v.SHA256 {
				v.SignatureMatch = "matches_signed_artifact"
			}
			return v, true
		}
	}
	return v, true
}
