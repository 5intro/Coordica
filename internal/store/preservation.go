package store

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
)

// PreservationDigest binds all persisted authoritative records and historical
// audit/idempotency/outbox receipts at an admission-fenced update boundary.
// It returns only a digest, never serialized private data or credentials.
func (t *Tx) PreservationDigest() (string, error) {
	h := sha256.New()
	for _, table := range []struct {
		query   string
		columns int
	}{
		{"SELECT kind,id,data FROM records ORDER BY kind,id", 3},
		{"SELECT CAST(sequence AS TEXT),data FROM audit ORDER BY sequence", 2},
		{"SELECT actor,key,digest,response FROM idempotency ORDER BY actor,key", 4},
		{"SELECT CAST(id AS TEXT),kind,object_id,CAST(delivered AS TEXT) FROM outbox ORDER BY id", 4},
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
