package selfupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestTrustSourceAndInvalidOverridesAreExplicitAndPrivate(t *testing.T) {
	for _, tc := range []struct {
		raw          string
		configured   bool
		source, code string
	}{
		{"", false, "builtin", ""},
		{officialReleasePublicKey, true, "configured", ""},
		{"", true, "empty_override", "empty_key_override"},
		{"  ", true, "empty_override", "empty_key_override"},
		{"private_fixture_should_never_leak", true, "invalid_override", "invalid_key_override"},
	} {
		key, report := configuredTrust(tc.raw, tc.configured)
		if report.Source != tc.source {
			t.Fatalf("source %+v, expected %s", report, tc.source)
		}
		if tc.code == "" {
			if len(key) != ed25519.PublicKeySize || len(report.Fingerprint) != 64 {
				t.Fatal("trusted public fingerprint missing")
			}
		} else {
			if len(key) != 0 || report.Fingerprint != "" {
				t.Fatal("invalid override fell back")
			}
			code, _ := trustProblem(report)
			if code != tc.code {
				t.Fatal(code)
			}
		}
		raw, _ := json.Marshal(report)
		if strings.Contains(string(raw), "private_fixture") || strings.Contains(string(raw), officialReleasePublicKey) {
			t.Fatal("trust report leaked key or configuration")
		}
	}
	t.Setenv(updateKeyEnv, "")
	m := NewManager(context.Background(), "v1", t.TempDir())
	s := m.Status()
	if s.State != "unconfigured" || s.FailureCode != "empty_key_override" || s.Trust.Source != "empty_override" || s.Supervisor.State != "foreground" {
		t.Fatalf("%+v", s)
	}
	t.Setenv(updateKeyEnv, "bad-secret-fixture")
	s = NewManager(context.Background(), "v1", t.TempDir()).Refresh()
	if s.FailureCode != "invalid_key_override" || s.State != "unconfigured" {
		t.Fatalf("%+v", s)
	}
	raw, _ := json.Marshal(s)
	if strings.Contains(string(raw), "bad-secret-fixture") {
		t.Fatal("status leaked override")
	}
}

func TestOldAndNewSupervisorReportsKeepActualParentSeparate(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(updateKeyEnv, base64.StdEncoding.EncodeToString(pub))
	child := &SupervisedChild{dir: t.TempDir(), nonce: strings.Repeat("a", 64)}
	if got := child.supervisorReport(); got.State != "legacy_or_unknown" || got.Build != nil || got.Trust != nil {
		t.Fatalf("invented older supervisor version: %+v", got)
	}
	b := Build{Commit: strings.Repeat("b", 40), Time: time.Now(), Platform: "windows-amd64", Clean: true}
	d := supervisorDiagnostic{Nonce: child.nonce, Build: b, Trust: TrustReport{Source: "builtin", Fingerprint: keyFingerprint(pub)}}
	if err = writeControl(child.dir, supervisorDiagnosticFile, d); err != nil {
		t.Fatal(err)
	}
	m := newManager(t.Context(), Client(), pub, Build{Commit: strings.Repeat("c", 40)}, "v1", t.TempDir(), time.Now)
	m.SetSupervisedChild(child)
	// SetSupervisedChild is diagnostic-only: cannot create install capability.
	got := m.copyStatus()
	if got.CanActivate || got.Supervisor.State != "managed" || got.Supervisor.Build.Commit != b.Commit || got.Supervisor.Build.Commit == got.Build.Commit || got.Supervisor.Trust.Source != "builtin" {
		t.Fatalf("bad report %+v", got)
	}
	for _, change := range []func(*supervisorDiagnostic){
		func(d *supervisorDiagnostic) { d.Nonce = strings.Repeat("c", 64) },
		func(d *supervisorDiagnostic) { d.Trust.Fingerprint = strings.Repeat("c", 64) },
		func(d *supervisorDiagnostic) { d.Trust.Source = "private_fixture" },
	} {
		invalid := d
		change(&invalid)
		if err = writeControl(child.dir, supervisorDiagnosticFile, invalid); err != nil {
			t.Fatal(err)
		}
		if got := child.supervisorReport(); got.State != "diagnostic_unverified" || got.Build != nil || got.Trust != nil {
			t.Fatalf("invalid report exposed %+v", got)
		}
	}
	_ = os.Remove(child.dir + "/" + supervisorDiagnosticFile)
}
