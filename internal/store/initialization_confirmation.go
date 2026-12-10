package store

import (
	"database/sql"
	"encoding/json"
	"errors"

	"coordica/internal/domain"
)

// InitializationConfirmation selects only the most recent exact matching audit
// row. Audit data is stored as JSON bytes, so use explicit text JSON extraction.
func (t *Tx) InitializationConfirmation(projectID, digest string) (domain.Event, error) {
	var event domain.Event
	var sequence int64
	var data []byte
	err := t.tx.QueryRowContext(t.ctx, `
		SELECT sequence, data FROM audit
		WHERE json_extract(CAST(data AS TEXT), '$.kind') = 'initialization.confirmed'
		  AND json_extract(CAST(data AS TEXT), '$.object_id') = ?
		  AND json_extract(CAST(data AS TEXT), '$.detail') = ?
		ORDER BY sequence DESC LIMIT 1`, projectID, digest).Scan(&sequence, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return event, domain.ErrNotFound
	}
	if err != nil {
		return event, err
	}
	if err = json.Unmarshal(data, &event); err != nil {
		return event, err
	}
	event.Sequence = sequence
	return event, nil
}
