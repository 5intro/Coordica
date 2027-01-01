package store

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"hash"
)

// PreservationDigest binds all persisted authoritative records and historical
// audit/idempotency/outbox receipts at an admission-fenced update boundary.
// It returns only a digest, never serialized private data or credentials.
func (t *Tx) PreservationDigest() (string, error) { return t.preservationDigest(false) }

// MaintenanceLiveDigest allows only ordinary observation timestamps to
// move between live attestation and confirmed shutdown. The final stopped
// witness still uses the complete PreservationDigest, including these bytes.
func (t *Tx) MaintenanceLiveDigest() (string, error) { return t.preservationDigest(true) }
func (t *Tx) preservationDigest(live bool) (string, error) {
	h := sha256.New()
	for _, table := range []struct {
		query   string
		columns int
	}{
		{"SELECT kind,id,data FROM records ORDER BY kind,id", 3},
		{"SELECT CAST(sequence AS TEXT),data FROM audit ORDER BY sequence", 2},
		{"SELECT actor,key,digest,response FROM idempotency ORDER BY actor,key", 4},
		{"SELECT CAST(id AS TEXT),kind,object_id,CAST(delivered AS TEXT) FROM outbox ORDER BY id", 4},
		{"SELECT CAST(version AS TEXT) FROM schema_version ORDER BY version", 1},
		{"SELECT CAST(sequence AS TEXT),application_id,stream_id,event_id,CAST(source_sequence AS TEXT),digest,data FROM runtime_events ORDER BY application_id,stream_id,sequence", 7},
		{"SELECT CAST(sequence AS TEXT),kind,execution_id,CAST(generation AS TEXT),CAST(input_version AS TEXT),event_key,data FROM leader_activity ORDER BY sequence", 7},
		{"SELECT project_id,requirement_id,filename,CAST(content_revision AS TEXT),sha256,content,CAST(size_bytes AS TEXT) FROM requirement_original ORDER BY project_id,requirement_id", 7},
		{"SELECT CAST(id AS TEXT),epoch FROM coordination_instance ORDER BY id", 2},
		{"SELECT CAST(sequence AS TEXT),id,project_id,author_id,anchor_kind,anchor_id,data FROM coordination_entry ORDER BY sequence", 7},
		{"SELECT CAST(entry_sequence AS TEXT),kind,object_id FROM coordination_reference ORDER BY entry_sequence,kind,object_id", 3},
		{"SELECT name,CAST(seq AS TEXT) FROM sqlite_sequence ORDER BY name", 2},
	} {
		preserveBytes(h, []byte(table.query))
		rows, e := t.tx.QueryContext(t.ctx, table.query)
		if e != nil {
			return "", e
		}
		for rows.Next() {
			values := make([][]byte, table.columns)
			targets := make([]any, table.columns)
			for i := range values {
				targets[i] = &values[i]
			}
			if e = rows.Scan(targets...); e != nil {
				rows.Close()
				return "", e
			}
			if live && table.columns == 3 && table.query == "SELECT kind,id,data FROM records ORDER BY kind,id" {
				var ignore string
				switch string(values[0]) {
				case "node":
					ignore = "last_seen"
				case "node_claim_presence":
					ignore = "ObservedAt"
				}
				if ignore != "" {
					var record map[string]json.RawMessage
					if e = json.Unmarshal(values[2], &record); e != nil {
						rows.Close()
						return "", e
					}
					delete(record, ignore)
					if values[2], e = json.Marshal(record); e != nil {
						rows.Close()
						return "", e
					}
				}
			}
			for _, v := range values {
				preserveBytes(h, v)
			}
		}
		e = rows.Err()
		closeErr := rows.Close()
		if e != nil {
			return "", e
		}
		if closeErr != nil {
			return "", closeErr
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func preserveBytes(h hash.Hash, v []byte) {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(len(v)))
	_, _ = h.Write(b[:])
	_, _ = h.Write(v)
}
