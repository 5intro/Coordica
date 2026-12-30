package app

import (
	"bytes"
	"path/filepath"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestClaimRetirementSealsOnlyExactOriginalUnassignedKey(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, dir)
	a := Actor{ID: "node_a", NodeID: "node_a", Role: "node"}
	b := Actor{ID: "node_b", NodeID: "node_b", Role: "node"}
	for _, actor := range []Actor{a, b} {
		if e := db.Update(t.Context(), func(tx *store.Tx) error { return tx.Put("node", actor.ID, domain.Node{ID: actor.ID}) }); e != nil {
			t.Fatal(e)
		}
	}
	req := domain.ClaimRequest{}
	receipt, err := s.RetireClaim(t.Context(), a, "original-key", req)
	if err != nil || receipt.Key != "original-key" || receipt.State != "sealed_no_assignment" {
		t.Fatalf("seal %+v %v", receipt, err)
	}
	again, err := s.RetireClaim(t.Context(), a, "original-key", req)
	if err != nil || again != receipt {
		t.Fatal("lost response retry", again, err)
	}
	// Identical delayed claim uses the original transactional digest. It
	// replays null instead of entering the allocation callback.
	got, err := mutateRecord(t.Context(), s, a, "original-key", "run.claim", req, nil, func(*store.Tx) (any, error) { t.Fatal("delayed claim allocated after retirement"); return nil, nil })
	if err != nil || !bytes.Equal(got, []byte("null")) {
		t.Fatalf("delayed claim receipt %s %v", got, err)
	}
	changed := req
	changed.ReviewContractVersion = 99
	if _, err = s.RetireClaim(t.Context(), a, "original-key", changed); err == nil {
		t.Fatal("different payload accepted")
	}
	assignment := domain.Assignment{Run: domain.Run{ID: "original-run", NodeID: b.NodeID, Generation: 1}}
	raw, err := mutateRecord(t.Context(), s, b, "original-key", "run.claim", req, nil, func(*store.Tx) (any, error) { return assignment, nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.RetireClaim(t.Context(), b, "original-key", req); err == nil {
		t.Fatal("real assignment erased")
	}
	readback, err := mutateRecord(t.Context(), s, b, "original-key", "run.claim", req, nil, func(*store.Tx) (any, error) { t.Fatal("existing assignment not replayed"); return nil, nil })
	if err != nil || !bytes.Equal(raw, readback) {
		t.Fatal("original assignment receipt changed")
	}
}
