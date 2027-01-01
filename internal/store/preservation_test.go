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
