package selfupdate

import (
	"coordica/internal/domain"
	"strings"
	"testing"
	"time"
)

func TestRuntimeIdentityIndependentOfClaimAndUpdateAuthority(t *testing.T) {
	raw, key, m, _, now := fixture(t)
	a := m.Artifacts[0]
	input := domain.NodeRuntimeReport{Identity: domain.NodeRuntimeIdentity{Tag: m.Tag, Commit: m.Commit, Platform: a.Platform, SHA256: a.SHA256, Size: a.Size, Clean: true, SignatureMatch: "claimed_match"}, Manifest: string(raw)}
	result, ok := validateRuntimeReport(input, now.Add(90*24*time.Hour), key)
	if !ok || result.SignatureMatch != "matches_signed_artifact" {
		t.Fatal(result)
	}
	input.Identity.SHA256 = strings.Repeat("0", 64)
	result, ok = validateRuntimeReport(input, now, key)
	if !ok || result.SignatureMatch != "mismatch" {
		t.Fatal(result)
	}
	input.Manifest = ""
	result, ok = validateRuntimeReport(input, now, key)
	if !ok || result.SignatureMatch != "unverified" {
		t.Fatal(result)
	}
	input.Manifest = string(raw) + " "
	// Valid whitespace is immaterial to signed payload, but wrong key is not.
	result, ok = ValidateRuntimeReport(input, now)
	if !ok || result.SignatureMatch != "invalid_manifest" {
		t.Fatal(result)
	}
}
