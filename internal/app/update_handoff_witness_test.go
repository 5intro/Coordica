package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/localfile"
	"coordica/internal/store"
)

func TestUpdateHandoffWitnessWithdrawalAndRestart(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, e := store.Open(filepath.Join(dir, "center.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = db.Close() }()
	s := New(db, dir)
	if e = db.Update(ctx, func(tx *store.Tx) error {
		return tx.Put("project", "project", domain.Project{ID: "project", Paused: true, Version: 1})
	}); e != nil {
		t.Fatal(e)
	}
	old, next := strings.Repeat("a", 40), strings.Repeat("b", 40)
	path := filepath.Join(dir, preservationWitnessFile)
	// Positive failure before or after witness creation but before any actual
	// install write must not leave a witness which later heartbeats invalidate.
	for _, writer := range []func(string, []byte) error{
		func(string, []byte) error { return os.ErrPermission },
		func(p string, b []byte) error {
			if e := localfile.WritePrivate(p, b); e != nil {
				return e
			}
			return os.ErrPermission
		},
	} {
		withdraw, e := s.prepareUpdateWitnessForHandoff(ctx, old, next, writer)
		if withdraw != nil || !errors.Is(e, os.ErrPermission) {
			t.Fatalf("unexpected preparation %v", e)
		}
		if _, e = os.Stat(path); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("stranded witness", e)
		}
	}
	withdraw, e := s.PrepareUpdateWitnessForHandoff(ctx, old, next)
	if e != nil {
		t.Fatal(e)
	}
	if e = withdraw(); e != nil {
		t.Fatal(e)
	}
	// Ordinary heartbeat/new mutation after admission reopened cannot block
	// source startup or retry because the exact newly written witness is gone.
	if e = db.Update(ctx, func(tx *store.Tx) error {
		return tx.Put("node", "fixture", domain.Node{ID: "fixture", LastSeen: time.Now()})
	}); e != nil {
		t.Fatal(e)
	}
	if e = s.VerifyUpdateWitness(ctx, old, false); e != nil {
		t.Fatal("restart blocked by withdrawn witness", e)
	}
	withdraw, e = s.PrepareUpdateWitnessForHandoff(ctx, old, next)
	if e != nil {
		t.Fatal(e)
	}
	if e = db.Update(ctx, func(tx *store.Tx) error {
		return tx.Put("node", "fixture", domain.Node{ID: "fixture", LastSeen: time.Now().Add(time.Hour)})
	}); e != nil {
		t.Fatal(e)
	}
	if e = withdraw(); !errors.Is(e, ErrUpdateWitnessUnresolved) {
		t.Fatal("changed ledger witness erased", e)
	}
	if _, e = os.Stat(path); e != nil {
		t.Fatal("unresolved witness disappeared", e)
	}
	if _, e = s.PrepareUpdateWitnessForHandoff(ctx, old, next); !errors.Is(e, ErrUpdateWitnessUnresolved) {
		t.Fatal("preexisting witness overwritten", e)
	}
	if e = s.VerifyUpdateWitness(ctx, old, false); e == nil {
		t.Fatal("startup accepted changed unresolved witness")
	}
}
func TestUpdateHandoffWitnessMalformedOrForeignWriteIsPreserved(t *testing.T) {
	dir := t.TempDir()
	db, e := store.Open(filepath.Join(dir, "center.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s := New(db, dir)
	if e = db.Update(t.Context(), func(tx *store.Tx) error {
		return tx.Put("project", "project", domain.Project{ID: "project", Paused: true, Version: 1})
	}); e != nil {
		t.Fatal(e)
	}
	old, next := strings.Repeat("a", 40), strings.Repeat("b", 40)
	write := func(p string, _ []byte) error {
		if e = localfile.WritePrivate(p, []byte("{")); e != nil {
			return e
		}
		return os.ErrPermission
	}
	withdraw, e := s.prepareUpdateWitnessForHandoff(t.Context(), old, next, write)
	if withdraw != nil || !errors.Is(e, ErrUpdateWitnessUnresolved) {
		t.Fatal("unknown witness treated safe", e)
	}
	raw, e := os.ReadFile(filepath.Join(dir, preservationWitnessFile))
	if e != nil || string(raw) != "{" {
		t.Fatal("unknown witness removed", e)
	}
}

// A process crash between a fully persisted witness and install.json does not
// permit mutation; the next original-build startup can verify the exact old
// state under its installation lease and consume it normally.
func TestUpdateHandoffWitnessExactOriginalRestartReconciles(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "center.db")
	db, e := store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	s := New(db, dir)
	if e = db.Update(ctx, func(tx *store.Tx) error {
		return tx.Put("project", "project", domain.Project{ID: "project", Paused: true, Version: 1})
	}); e != nil {
		t.Fatal(e)
	}
	old, next := strings.Repeat("a", 40), strings.Repeat("b", 40)
	if _, e = s.PrepareUpdateWitnessForHandoff(ctx, old, next); e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	db, e = store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s = New(db, dir)
	if e = s.VerifyUpdateWitness(ctx, old, false); e != nil {
		t.Fatal(e)
	}
	if e = s.VerifyUpdateWitness(ctx, old, true); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(dir, preservationWitnessFile)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("exact original restart did not reconcile witness", e)
	}
}

func TestUpdateHandoffWitnessReplacingIdenticalBytesDoesNotWithdraw(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, e := store.Open(filepath.Join(dir, "center.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s := New(db, dir)
	if e = db.Update(ctx, func(tx *store.Tx) error {
		return tx.Put("project", "project", domain.Project{ID: "project", Paused: true, Version: 1})
	}); e != nil {
		t.Fatal(e)
	}
	old, next := strings.Repeat("a", 40), strings.Repeat("b", 40)
	withdraw, e := s.PrepareUpdateWitnessForHandoff(ctx, old, next)
	if e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(dir, preservationWitnessFile)
	raw, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(p, p+".prior"); e != nil {
		t.Fatal(e)
	}
	if e = localfile.WritePrivate(p, raw); e != nil {
		t.Fatal(e)
	}
	if e = withdraw(); !errors.Is(e, ErrUpdateWitnessUnresolved) {
		t.Fatal("replacement witness withdrawn", e)
	}
	for _, f := range []string{p, p + ".prior"} {
		if b, e := os.ReadFile(f); e != nil || string(b) != string(raw) {
			t.Fatal("witness bytes changed", e)
		}
	}
}
