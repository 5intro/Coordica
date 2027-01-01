package networkconfig

import (
	"strings"
	"testing"
)

func TestSavedProfilesRequireRestartAndNeverExposeEnvironmentSecrets(t *testing.T) {
	activeSettings.Lock()
	before := activeSettings.value
	activeSettings.Unlock()
	defer func() { activeSettings.Lock(); activeSettings.value = before; activeSettings.Unlock() }()
	dir := t.TempDir()
	m, err := LoadSettings(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("COORDICA_MODEL_HTTPS_PROXY", "http://fixture-user:fixture-pass@local.invalid")
	initial := m.Status()
	s := Settings{Profiles: map[Component]Profile{Update: {Mode: "custom", Origin: "http://update.invalid:81"}, Git: {Mode: "direct"}}}
	result, err := m.Save(SaveRequest{ExpectedRevision: initial.Revision, Settings: s})
	if err != nil || !result.RestartRequired {
		t.Fatal("pending change not stored", err)
	}
	p, _ := ResolveLocal(Update)
	if p["HTTPS_PROXY"] == "http://update.invalid:81" {
		t.Fatal("active operation changed before restart")
	}
	if _, err = m.Save(SaveRequest{ExpectedRevision: initial.Revision, Settings: s}); err != ErrRevision {
		t.Fatal("stale revision accepted", err)
	}
	m, err = LoadSettings(dir)
	if err != nil || m.Status().RestartRequired {
		t.Fatal("restart did not activate", err)
	}
	p, _ = ResolveLocal(Update)
	if p["HTTPS_PROXY"] != "http://update.invalid:81" {
		t.Fatal("missing saved proxy")
	}
	p, _ = ResolveLocal(Git)
	if len(p) != 0 {
		t.Fatal("direct Git leaked proxy")
	}
	for _, v := range m.Status().Profiles {
		if strings.Contains(v.Saved.Origin, "fixture-pass") {
			t.Fatal("secret leaked")
		}
	}
	bad := Settings{Profiles: map[Component]Profile{Git: {Mode: "custom", Origin: "http://user:secret@proxy.invalid"}}}
	if _, err = m.Save(SaveRequest{ExpectedRevision: m.Status().Revision, Settings: bad}); err != ErrProfile {
		t.Fatal("saved proxy credentials", err)
	}
}

func TestSavedBypassListRejectsCredentialAndURL(t *testing.T) {
	for _, value := range []string{"http://user:pass@localhost", "abc=token", "host/path", "user@host", "host:secret"} {
		if ValidBypassList(value) {
			t.Fatal("accepted unsupported bypass value")
		}
	}
	if !ValidBypassList("localhost,.example.invalid,127.0.0.1:80,[::1]:90,10.0.0.0/8,*.fixture.invalid") {
		t.Fatal("ordinary bypass list rejected")
	}
}
