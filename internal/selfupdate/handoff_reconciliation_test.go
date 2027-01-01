package selfupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"coordica/internal/domain"
)

func TestInstallReceiptReconciliationBeforeAfterAndUnknownWrite(t *testing.T) {
	for _, v := range []struct {
		name    string
		write   func(string, string, any) error
		want    error
		receipt bool
	}{
		{"fail-before", func(string, string, any) error { return os.ErrPermission }, os.ErrPermission, false},
		{"fail-after-exact", func(d, n string, a any) error {
			if e := writeControl(d, n, a); e != nil {
				return e
			}
			return os.ErrPermission
		}, nil, true},
		{"success-without-receipt", func(string, string, any) error { return nil }, ErrHandoffUnresolved, false},
		{"malformed", func(d, n string, _ any) error {
			_ = os.WriteFile(filepath.Join(d, n), []byte("{"), 0600)
			return os.ErrPermission
		}, ErrHandoffUnresolved, true},
		{"foreign", func(d, n string, a any) error {
			r := a.(installRequest)
			r.Nonce = strings.Repeat("f", 64)
			_ = writeControl(d, n, r)
			return os.ErrPermission
		}, ErrHandoffUnresolved, true},
	} {
		t.Run(v.name, func(t *testing.T) {
			dir := t.TempDir()
			nonce := strings.Repeat("a", 64)
			t.Setenv(childControlEnv, dir)
			t.Setenv(childNonceEnv, nonce)
			c, e := ChildFromEnvironment()
			if e != nil {
				t.Fatal(e)
			}
			if e = writeControl(dir, "active.json", childReceipt{Nonce: nonce, PID: os.Getpid(), Build: CurrentBuild()}); e != nil {
				t.Fatal(e)
			}
			e = c.requestInstall(strings.Repeat("b", 64), []byte("fixture"), filepath.Join(dir, "artifact.verified"), v.write)
			if !errors.Is(e, v.want) {
				t.Fatalf("outcome %v want %v", e, v.want)
			}
			_, e = os.Stat(filepath.Join(dir, "install.json"))
			if (e == nil) != v.receipt {
				t.Fatal("unexpected receipt existence", e)
			}
			if v.receipt && c.EnsureInstallAbsent() == nil {
				t.Fatal("existing receipt permitted overwrite")
			}
		})
	}
}
func TestInstallReceiptMissingOriginalControlDirectoryNeverProvesAbsence(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "control")
	if e := os.Mkdir(old, 0700); e != nil {
		t.Fatal(e)
	}
	nonce := strings.Repeat("a", 64)
	t.Setenv(childControlEnv, old)
	t.Setenv(childNonceEnv, nonce)
	c, e := ChildFromEnvironment()
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(old, filepath.Join(dir, "moved")); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(old, 0700); e != nil {
		t.Fatal(e)
	}
	if e = writeControl(old, "active.json", childReceipt{Nonce: nonce, PID: os.Getpid(), Build: CurrentBuild()}); e != nil {
		t.Fatal(e)
	}
	if e = c.EnsureInstallAbsent(); !errors.Is(e, ErrHandoffUnresolved) {
		t.Fatal("replaced control directory accepted", e)
	}
}
func TestUnresolvedHandoffManagerAndGateStayClosed(t *testing.T) {
	g := NewAdmissionGate()
	g.Open()
	m := &Manager{ctx: t.Context(), now: time.Now, status: Status{State: "staged", Offer: &Offer{ID: "fixture"}}, activate: func(string, []byte, string) error {
		return g.Freeze(t.Context(), func() error { return ErrHandoffUnresolved })
	}, readiness: func(context.Context, string, bool) domain.UpdateReadiness { return domain.UpdateReadiness{Ready: true} }}
	if _, e := m.RetryActivation("fixture"); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(time.Second)
	for {
		st := m.Status()
		if st.FailureCode == "activation_handoff_unresolved" {
			if st.Readiness == nil || st.Readiness.Ready || st.RestartConfirmed {
				t.Fatal("unknown outcome falsely ready")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("missing persistent gate status")
		}
		time.Sleep(time.Millisecond)
	}
	if leave, ok := g.Enter(); ok {
		leave()
		t.Fatal("admission reopened")
	}
	g.Open()
	if leave, ok := g.Enter(); ok {
		leave()
		t.Fatal("Open reopened unresolved gate")
	}
	if st := m.Refresh(); st.FailureCode != "activation_handoff_unresolved" || st.Readiness.Ready {
		t.Fatal("refresh lost unresolved blocker")
	}
	if _, e := m.RetryActivation("fixture"); e == nil {
		t.Fatal("unknown handoff can be repeated")
	}
}
