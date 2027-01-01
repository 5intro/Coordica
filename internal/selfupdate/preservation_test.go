package selfupdate

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStationaryPreservationSupervisorCapabilitySeparateReceipt(t *testing.T) {
	dir := t.TempDir()
	nonce := strings.Repeat("a", 64)
	key := make(ed25519.PublicKey, ed25519.PublicKeySize)
	for i := range key {
		key[i] = byte(i + 1)
	}
	t.Setenv("COORDICA_UPDATE_PUBLIC_KEY", base64.StdEncoding.EncodeToString(key))
	child := &SupervisedChild{dir: dir, nonce: nonce}
	trust := TrustReport{Source: "configured", Fingerprint: keyFingerprint(key)}
	diag := supervisorDiagnostic{Nonce: nonce, Build: Build{Clean: true, Commit: strings.Repeat("b", 40), Time: time.Now(), Platform: "windows-amd64"}, Trust: trust}
	if e := writeControl(dir, supervisorDiagnosticFile, diag); e != nil {
		t.Fatal(e)
	}
	if child.SupportsStationaryPreservation() {
		t.Fatal("legacy supervisor capability inferred")
	}
	for _, proof := range []preservationSupervisor{
		{Nonce: "wrong", Protocol: preservationProtocol, StoppedBackupAndRollback: true},
		{Nonce: nonce, Protocol: "unknown", StoppedBackupAndRollback: true},
		{Nonce: nonce, Protocol: preservationProtocol, StoppedBackupAndRollback: false},
	} {
		if e := writeControl(dir, preservationCapabilityFile, proof); e != nil {
			t.Fatal(e)
		}
		if child.SupportsStationaryPreservation() {
			t.Fatal("unverified supervisor capability accepted", proof)
		}
	}
	if e := writeControl(dir, preservationCapabilityFile, preservationSupervisor{Nonce: nonce, Protocol: preservationProtocol, StoppedBackupAndRollback: true}); e != nil {
		t.Fatal(e)
	}
	if !child.SupportsStationaryPreservation() {
		t.Fatal("verified positive stopped-data capability rejected")
	}
	if e := os.Remove(filepath.Join(dir, supervisorDiagnosticFile)); e != nil {
		t.Fatal(e)
	}
	if child.SupportsStationaryPreservation() {
		t.Fatal("capability accepted without matching trusted parent diagnostic")
	}
}
func TestPreservationTargetCompatibilityExactIdentity(t *testing.T) {
	offer := Offer{Commit: strings.Repeat("a", 40)}
	b := PreservationCompatibility{Protocol: preservationProtocol, Commit: offer.Commit, APIVersion: "v1", DataSchema: 1, StationaryCandidates: true}
	if !compatibilityMatches(b, offer, "v1", 1) {
		t.Fatal("matching compatibility refused")
	}
	if compatibilityMatches(b, offer, "v1", 1, 1) {
		t.Fatal("candidate-only target permitted held delivery outcome")
	}
	b.DeliveryOutcomeVersion = 1
	if !compatibilityMatches(b, offer, "v1", 1, 1) || compatibilityMatches(b, offer, "v1", 1, 2) {
		t.Fatal("held delivery version not fenced")
	}

	for _, mutate := range []func(*PreservationCompatibility){func(x *PreservationCompatibility) { x.APIVersion = "other" }, func(x *PreservationCompatibility) { x.DataSchema = 2 }, func(x *PreservationCompatibility) { x.Commit = strings.Repeat("b", 40) }, func(x *PreservationCompatibility) { x.Protocol = "other" }, func(x *PreservationCompatibility) { x.StationaryCandidates = false }} {
		x := b
		mutate(&x)
		if compatibilityMatches(x, offer, "v1", 1) {
			t.Fatal("incompatible declaration accepted", x)
		}
	}
}
