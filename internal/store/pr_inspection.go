package store

import (
	"encoding/json"
	"errors"
)

// PRInspectionHistoryPage walks only a card's own historical records,
// newest first. Callers must authorize the parent card before this read.
func PRInspectionHistoryPage[T any](tx *Tx, kind, card string, before int64, limit int) ([]T, int64, error) {
	if kind != "pr_inspection_round" && kind != "pr_inspection_binding" && kind != "pr_node_patrol_receipt" && kind != "pr_internal_human_review_event" || before < 0 || limit < 1 || limit > 50 {
		return nil, 0, errors.New("invalid inspection history page")
	}
	rows, err := tx.tx.QueryContext(tx.ctx, `SELECT rowid,data FROM records
	 WHERE kind=? AND json_extract(data,'$.card_id')=? AND (?=0 OR rowid<?)
	 ORDER BY rowid DESC LIMIT ?`, kind, card, before, before, limit+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []T{}
	var next, last int64
	for rows.Next() {
		var row int64
		var raw []byte
		var item T
		if err = rows.Scan(&row, &raw); err != nil {
			return nil, 0, err
		}
		if len(out) == limit {
			next = last
			break
		}
		if err = json.Unmarshal(raw, &item); err != nil {
			return nil, 0, err
		}
		out = append(out, item)
		last = row
	}
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	return out, next, nil
}
