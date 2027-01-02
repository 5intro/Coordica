package store

import (
	"encoding/json"
	"errors"
)

// The caller authorizes the parent card before paging its dedicated ledger.
func PRReviewAuditPage[T any](tx *Tx, kind, card string, before int64, limit int) ([]T, int64, error) {
	if (kind != "pr_review_issue" && kind != "pr_review_issue_event") || before < 0 || limit < 1 || limit > 50 {
		return nil, 0, errors.New("invalid PR review audit page")
	}
	rows, e := tx.tx.QueryContext(tx.ctx, `SELECT rowid,data FROM records WHERE kind=? AND json_extract(data,'$.card_id')=? AND (?=0 OR rowid<?) ORDER BY rowid DESC LIMIT ?`, kind, card, before, before, limit+1)
	if e != nil {
		return nil, 0, e
	}
	defer rows.Close()
	out := []T{}
	var last, next int64
	for rows.Next() {
		var row int64
		var raw []byte
		var item T
		if e = rows.Scan(&row, &raw); e != nil {
			return nil, 0, e
		}
		if len(out) == limit {
			next = last
			break
		}
		if e = json.Unmarshal(raw, &item); e != nil {
			return nil, 0, e
		}
		out = append(out, item)
		last = row
	}
	return out, next, rows.Err()
}
