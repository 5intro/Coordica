package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/selfupdate"
	"coordica/internal/store"
)

func TestCenterUpdateHandoffFailsClosedOrWithdrawsExactWitness(t *testing.T) {
	for _, v := range []struct {
		name                                 string
		request                              error
		absenceSecond                        error
		wantFrozen, wantWitness, wantRestart bool
	}{
		{"failure-before-write", os.ErrPermission, nil, false, false, false},
		{"failure-reconciled-exact", nil, nil, true, true, true},
		{"unknown-write", selfupdate.ErrHandoffUnresolved, nil, true, true, false},
		{"receipt-appeared", os.ErrPermission, selfupdate.ErrHandoffUnresolved, true, true, false},
	} {
		t.Run(v.name, func(t *testing.T) {
			dir := t.TempDir()
			db, e := store.Open(filepath.Join(dir, "center.db"))
			if e != nil {
				t.Fatal(e)
			}
			defer db.Close()
			s := app.New(db, dir)
			if e = db.Update(t.Context(), func(tx *store.Tx) error {
				return tx.Put("project", "project", domain.Project{ID: "project", Paused: true, Version: 1})
			}); e != nil {
				t.Fatal(e)
			}
			g := selfupdate.NewAdmissionGate()
			g.Open()
			calls := 0
			old, next := strings.Repeat("a", 40), strings.Repeat("b", 40)
			e = g.Freeze(t.Context(), func() error {
				return commitCenterUpdateHandoff(func() error {
					calls++
					if calls == 2 {
						return v.absenceSecond
					}
					return nil
				}, func() (func() error, error) { return s.PrepareUpdateWitnessForHandoff(t.Context(), old, next) }, func() error { return v.request })
			})
			if (e == nil) != v.wantRestart {
				t.Fatal("restart outcome", e)
			}
			_, present := os.Stat(filepath.Join(dir, "update-preservation-witness.json"))
			if (present == nil) != v.wantWitness {
				t.Fatal("witness outcome", present)
			}
			leave, ok := g.Enter()
			if ok {
				leave()
			}
			if ok == v.wantFrozen {
				t.Fatal("unexpected admission state")
			}
			if v.wantWitness && !v.wantRestart && !errors.Is(e, selfupdate.ErrHandoffUnresolved) {
				t.Fatal("unknown witness failed open", e)
			}
			if !v.wantWitness {
				if e = db.Update(t.Context(), func(tx *store.Tx) error { return tx.Put("node", "fixture", domain.Node{ID: "fixture"}) }); e != nil {
					t.Fatal(e)
				}
				if e = s.VerifyUpdateWitness(t.Context(), old, false); e != nil {
					t.Fatal("source startup blocked after safe failure", e)
				}
			}
		})
	}
}
