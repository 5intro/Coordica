package store

import (
	"encoding/json"

	"coordica/internal/domain"
)

// Read the recent exact-source stopped runs directly, instead of loading
// every unrelated task and historical receipt into the Explorer request.
func TestSourceRuns(tx *Tx, commit string) ([]domain.Run, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, `SELECT data FROM records WHERE kind='run'
 AND json_extract(data,'$.quiescent')=1
 AND json_extract(data,'$.state') IN ('succeeded','failed')
 AND json_extract(data,'$.finished_at') IS NOT NULL
 AND ((json_extract(data,'$.kind') IN ('verification','validation') AND json_extract(data,'$.base')=?)
 OR (json_extract(data,'$.kind') NOT IN ('verification','validation') AND json_extract(data,'$.head')=?))
 ORDER BY json_extract(data,'$.finished_at') DESC, id DESC LIMIT 100`, commit, commit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Run
	for rows.Next() {
		var raw []byte
		var r domain.Run
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
