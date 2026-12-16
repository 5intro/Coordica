package store

import (
	"encoding/json"

	"coordica/internal/domain"
)

// CommandReviewAudit returns only existing Owner audit envelopes from this Center.
// Read one extra row so an ambiguous history cannot look like a single answer.
func (t *Tx) CommandReviewAudit(id string) ([]domain.Event, error) {
	rows, err := t.tx.QueryContext(t.ctx, `
		SELECT sequence, data FROM audit
		WHERE json_extract(CAST(data AS TEXT), '$.object_id') = ?
		  AND json_extract(CAST(data AS TEXT), '$.kind') IN (
		    'runtime.command.requested', 'runtime.command.decision_recorded', 'runtime.command.expired')
		ORDER BY sequence LIMIT 3`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []domain.Event
	for rows.Next() {
		var e domain.Event
		var seq int64
		var raw []byte
		if err := rows.Scan(&seq, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &e); err != nil {
			return nil, err
		}
		e.Sequence = seq
		events = append(events, e)
	}
	return events, rows.Err()
}
