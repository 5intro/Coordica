package app

import (
	"path/filepath"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestUpdateReadyRequiresPausedAndPositiveStoppedReceipts(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "center.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, dir)
	if err = s.UpdateReady(t.Context()); err != nil {
		t.Fatalf("empty center %v", err)
	}
	put := func(kind, id string, value any) {
		t.Helper()
		if e := db.Update(t.Context(), func(tx *store.Tx) error { return tx.Put(kind, id, value) }); e != nil {
			t.Fatal(e)
		}
	}
	project := domain.Project{ID: "project"}
	put("project", "project", project)
	if err = s.UpdateReady(t.Context()); err == nil {
		t.Fatal("unpaused project accepted")
	}
	project.Paused = true
	put("project", "project", project)
	if err = s.UpdateReady(t.Context()); err != nil {
		t.Fatal(err)
	}
	run := domain.Run{ID: "run", State: "lost"}
	put("run", "run", run)
	if err = s.UpdateReady(t.Context()); err == nil {
		t.Fatal("unknown stopped process accepted")
	}
	run.Quiescent = true
	put("run", "run", run)
	if err = s.UpdateReady(t.Context()); err != nil {
		t.Fatal(err)
	}
	op := domain.InitializationOperation{ID: "init", State: "unknown_live"}
	put("initialization_operation", "init", op)
	if err = s.UpdateReady(t.Context()); err == nil {
		t.Fatal("unknown initialization accepted")
	}
	op.State = "completed"
	op.Settled = true
	op.TreeStopped = true
	put("initialization_operation", "init", op)
	if err = s.UpdateReady(t.Context()); err != nil {
		t.Fatal(err)
	}
}
