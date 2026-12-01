package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"coordica/internal/agent/appserver"
	"coordica/internal/runtime"
	"coordica/internal/store"
)

func readRuntimeTurnInputs(path, effort string) ([]string, error) {
	if path == "" && effort == "" {
		return nil, nil
	}
	if path == "" || effort == "" || len(effort) > 128 || !utf8.ValidString(effort) ||
		strings.ContainsFunc(effort, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return nil, errors.New("runtime-session requires --turns-file and an explicit --effort together")
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("runtime-session turns file must be an existing regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	// Each of the two text values may use six JSON bytes per input byte.
	const limit = 12*runtime.MaxTurnTextBytes + 64
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	var turns []string
	if len(raw) > limit || !utf8.Valid(raw) || json.Unmarshal(raw, &turns) != nil || len(turns) != 2 {
		return nil, errors.New("runtime-session turns file must contain a bounded JSON array of two strings")
	}
	for _, text := range turns {
		if strings.TrimSpace(text) == "" || len(text) > runtime.MaxTurnTextBytes {
			return nil, errors.New("runtime-session turn text must be nonempty and at most 64 KiB")
		}
		if err := appserver.PreflightTextTurn(text, effort); err != nil {
			return nil, fmt.Errorf("runtime-session turn cannot fit the native protocol frame: %w", err)
		}
	}
	return turns, nil
}

func runRuntimeSessionTurns(ctx context.Context, producer *runtime.BindingProducer, credential runtime.Credential,
	binding runtime.Binding, turns []string,
) error {
	for index, input := range turns {
		turnCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		_, err := producer.RunTextTurn(turnCtx, credential, runtime.TurnRunRequest{BindingID: binding.ID,
			ExpectedVersion: binding.Version, Generation: binding.Generation, Ordinal: index + 1, Text: input})
		cancel()
		if err != nil {
			return fmt.Errorf("runtime-session turn %d: %w", index+1, err)
		}
	}
	return nil
}

func readReopenedTurnResults(ctx context.Context, path string, credential runtime.Credential, bindingID string,
) ([]runtime.TurnResult, error) {
	db, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	results, err := runtime.New(db).ReadTurnResults(ctx, credential, bindingID)
	return results, errors.Join(err, db.Close())
}

func completedRuntimeTurns(results []runtime.TurnResult) bool {
	return len(results) == 2 && results[0].Status == "completed" && results[1].Status == "completed"
}
