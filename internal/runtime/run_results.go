package runtime

import (
	"context"
	"errors"

	"coordica/internal/domain"
	"coordica/internal/store"
)

type ReadRunResultsRequest struct {
	TaskID        string
	RunID         string
	RunGeneration int64
}

// RunResults is the application projection of one exact persisted Run.
type RunResults struct {
	TaskID        string          `json:"task_id"`
	RunID         string          `json:"run_id"`
	RunGeneration int64           `json:"run_generation"`
	Turns         []RunTurnResult `json:"turns"`
}

type RunTurnResult struct {
	Ordinal int    `json:"ordinal"`
	Status  string `json:"status"`
	Text    string `json:"text,omitempty"`
}

// ReadRunResults checks current read authority and projects at most two stored
// turns. A Run with no binding can be observed before native work starts.
func (l *Ledger) ReadRunResults(ctx context.Context, credential Credential, request ReadRunResultsRequest) (RunResults, error) {
	if l == nil || l.db == nil || !identifier(request.TaskID, 128) || !identifier(request.RunID, 128) || request.RunGeneration <= 0 {
		return RunResults{}, ErrInvalid
	}
	var result RunResults
	err := l.db.View(ctx, func(tx *store.Tx) error {
		grant, err := authorize(tx, credential, Read)
		if err != nil {
			return err
		}
		task, err := taskFor(tx, grant, request.TaskID)
		if err != nil {
			return err
		}
		run, err := runFor(tx, grant, request.TaskID, request.RunID, false)
		if err != nil {
			return err
		}
		if task.ID != request.TaskID || run.ID != request.RunID || run.Generation != request.RunGeneration {
			return ErrConflict
		}
		turns, err := readRunTurns(tx, grant, run)
		if err != nil {
			return err
		}
		result = RunResults{TaskID: task.ID, RunID: run.ID, RunGeneration: run.Generation, Turns: turns}
		return nil
	})
	if err != nil {
		return RunResults{}, err
	}
	return result, nil
}

func readRunTurns(tx *store.Tx, grant Grant, run Run) ([]RunTurnResult, error) {
	result := make([]RunTurnResult, 0, 2)
	var bindingID string
	err := tx.Get(kindBindingRun, run.ID, &bindingID)
	if errors.Is(err, domain.ErrNotFound) && run.NativeDisposition == "not_started" {
		return result, nil
	}
	if err != nil || !identifier(bindingID, 128) {
		return nil, ErrConflict
	}
	binding, _, _, err := bindingFor(tx, grant, bindingID, false)
	if err != nil || binding.ID != bindingID || binding.TaskID != run.TaskID || binding.RunID != run.ID {
		return nil, ErrConflict
	}
	turns, err := readTurnResults(tx, binding)
	if err != nil {
		return nil, err
	}
	for _, turn := range turns {
		view := RunTurnResult{Ordinal: turn.Ordinal, Status: turn.Status}
		switch turn.Status {
		case "completed":
			if !validTurnText(turn.Text) {
				return nil, ErrConflict
			}
			view.Text = turn.Text
		case "pending", "unknown", "failed", "rejected", "interrupted":
		default:
			return nil, ErrConflict
		}
		result = append(result, view)
	}
	return result, nil
}
