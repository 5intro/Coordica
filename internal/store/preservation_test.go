package store

import (
	"path/filepath"
	"testing"
)

func TestPreservationDigestBindsSeparateAuthoritativeHistories(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "center.db")
	db, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = db.Close() }()
	digest := func() string {
		t.Helper()
		var d string
		e := db.View(ctx, func(tx *Tx) error { var err error; d, err = tx.PreservationDigest(); return err })
		if e != nil {
			t.Fatal(e)
		}
		return d
	}
	exec := func(q string) {
		t.Helper()
		if e := db.Update(ctx, func(tx *Tx) error { _, err := tx.tx.ExecContext(ctx, q); return err }); e != nil {
			t.Fatal(e)
		}
	}
	for _, q := range []string{
		`INSERT INTO runtime_events(sequence,application_id,stream_id,event_id,source_sequence,digest,data) VALUES(1,'a','s','e',1,'fixture',X'01')`,
		`INSERT INTO leader_activity(kind,execution_id,generation,input_version,event_key,data) VALUES('planning','plan',1,1,'event',X'02')`,
		`INSERT INTO requirement_original(project_id,requirement_id,filename,content_revision,sha256,content,size_bytes) VALUES('p','r','fixture.md',1,'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',X'03',1)`,
		`UPDATE coordination_instance SET epoch='changed-fixture' WHERE id=1`,
		`INSERT INTO coordination_entry(id,project_id,author_id,anchor_kind,anchor_id,data) VALUES('n','p','node','task','t',X'04')`,
		`INSERT INTO coordination_reference(entry_sequence,kind,object_id) VALUES((SELECT sequence FROM coordination_entry WHERE id='n'),'task','t')`,
	} {
		old := digest()
		exec(q)
		if next := digest(); next == old {
			t.Fatal("history mutation not included in preservation witness", q)
		}
	}
	before := digest()
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	db, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	if got := digest(); got != before {
		t.Fatal("reopen changed preserved history digest")
	}
}

func TestMaintenanceLiveDigestOnlyPermitsKnownObservationTimestamps(t *testing.T) {
	ctx := t.Context()
	db, e := Open(filepath.Join(t.TempDir(), "center.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	put := func(kind, id string, value any) {
		t.Helper()
		if e = db.Update(ctx, func(tx *Tx) error { return tx.Put(kind, id, value) }); e != nil {
			t.Fatal(e)
		}
	}
	digests := func() (string, string) {
		t.Helper()
		var a, b string
		if e = db.View(ctx, func(tx *Tx) error {
			var e error
			a, e = tx.PreservationDigest()
			if e != nil {
				return e
			}
			b, e = tx.MaintenanceLiveDigest()
			return e
		}); e != nil {
			t.Fatal(e)
		}
		return a, b
	}
	node := map[string]any{"last_seen": "one", "version": 1, "revoked": false, "future_authority": "retained"}
	presence := map[string]any{"ObservedAt": "one", "Digest": "fixture"}
	put("node", "original", node)
	put("node_claim_presence", "original", presence)
	a, b := digests()
	node["last_seen"] = "two"
	presence["ObservedAt"] = "two"
	put("node", "original", node)
	put("node_claim_presence", "original", presence)
	c, d := digests()
	if a == c || b != d {
		t.Fatal("only live observation time can drift")
	}
	for _, change := range []func(){
		func() { node["revoked"] = true; put("node", "original", node) },
		func() { node["future_authority"] = "different"; put("node", "original", node) },
		func() { presence["Digest"] = "different"; put("node_claim_presence", "original", presence) },
		func() { put("task", "original", map[string]any{"version": 2}) },
		func() { put("candidate", "original", map[string]any{"state": "accepted"}) },
		func() {
			if e = db.Update(ctx, func(tx *Tx) error { return tx.Remember("node_original", "new-key", "fixture", nil) }); e != nil {
				t.Fatal(e)
			}
		},
	} {
		_, before := digests()
		change()
		_, after := digests()
		if before == after {
			t.Fatal("authority or idempotency mutation ignored")
		}
	}
}
