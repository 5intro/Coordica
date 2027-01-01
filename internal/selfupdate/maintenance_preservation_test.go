package selfupdate

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"coordica/internal/localfile"
	"coordica/internal/store"
)

// This exercises existing stopped-data recovery on a synthetic mixed-candidate
// ledger. It does not authorize offline activation or prove process shutdown.
func TestMaintenanceStoppedMixedCandidateBackupPreservesIdentityAndLedger(t *testing.T) {
	ctx := t.Context()
	data := filepath.Join(t.TempDir(), "中心 数据")
	ledger := filepath.Join(data, "coordica.db")
	db, err := store.Open(ledger)
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		kind, id string
		value    map[string]any
	}{
		{"project", "p", map[string]any{"id": "p", "paused": true, "version": 12}},
		{"node", "n", map[string]any{"id": "n", "version": 3, "revoked": false}},
		{"task", "t", map[string]any{"id": "t", "authorization_version": 8, "approved_version": 8, "development_node_id": "n", "current_candidate_id": "ready"}},
		{"candidate", "accepted", map[string]any{"id": "accepted", "state": "accepted", "commit": "fixture-old", "source_run_id": "source"}},
		{"candidate", "ready", map[string]any{"id": "ready", "state": "ready_to_land", "approved_commit": "fixture-fixed", "commit": "fixture-fixed", "source_run_id": "source", "check_run_id": "check", "authorization_version": 8, "review": map[string]any{"run_id": "review", "verdict": "approve"}}},
		{"candidate", "review", map[string]any{"id": "review", "state": "reviewing", "commit": "fixture-other"}},
		{"run", "source", map[string]any{"id": "source", "state": "succeeded", "quiescent": true, "node_id": "n"}},
		{"run", "check", map[string]any{"id": "check", "state": "succeeded", "quiescent": true}},
		{"run", "review", map[string]any{"id": "review", "state": "succeeded", "quiescent": true}},
	}
	err = db.Update(ctx, func(tx *store.Tx) error {
		for _, r := range rows {
			if e := tx.Put(r.kind, r.id, r.value); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	contents := map[string][]byte{"owner.token": []byte("synthetic-owner"), "relay.json": []byte("synthetic-relay"), "certs/node.pem": []byte("synthetic-node-cert"), "artifacts/fixed.bundle": []byte("synthetic-candidate"), "repository/.git/objects/fixture": []byte("synthetic-object"), "planning-outcomes/receipt.json": []byte("synthetic-receipt")}
	for rel, b := range contents {
		if err = localfile.WritePrivate(filepath.Join(data, filepath.FromSlash(rel)), b); err != nil {
			t.Fatal(err)
		}
	}
	contents["coordica.db"], err = os.ReadFile(ledger)
	if err != nil {
		t.Fatal(err)
	}
	backup, err := backupStoppedData(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	_, digest, err := readBackupManifest(backup)
	if err != nil {
		t.Fatal(err)
	}
	// Model a failed new process changing a synthetic data copy, then stopping.
	db, err = store.Open(ledger)
	if err != nil {
		t.Fatal(err)
	}
	err = db.Update(ctx, func(tx *store.Tx) error {
		return tx.Put("candidate", "ready", map[string]any{"id": "ready", "state": "failed-fixture"})
	})
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	failedBytes, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(failedBytes, contents["coordica.db"]) {
		t.Fatal("fixture mutation did not change ledger")
	}
	failed, err := recoverStoppedData(ctx, data, backup, digest)
	if err != nil {
		t.Fatal(err)
	}
	for rel, want := range contents {
		for _, root := range []string{data, filepath.Join(backup, "data")} {
			path := filepath.Join(root, filepath.FromSlash(rel))
			got, e := os.ReadFile(path)
			if e != nil || !bytes.Equal(got, want) {
				t.Fatalf("original material %s changed: %v", rel, e)
			}
			if e = localfile.CheckPrivate(path); e != nil {
				t.Fatalf("private material %s changed permissions: %v", rel, e)
			}
		}
	}
	got, err := os.ReadFile(filepath.Join(failed, "coordica.db"))
	if err != nil || !bytes.Equal(got, failedBytes) {
		t.Fatal("failed ledger not preserved", err)
	}
}
