package agent

import (
	"context"
	"errors"
	"testing"
)

func TestJSONLPromptNotSentAfterStartRejected(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	written := 0
	write := func(input []byte) error { written += len(input); return nil }
	if err := writeJSONLPrompt(ctx, "source", write); !errors.Is(err, context.Canceled) || written != 0 {
		t.Fatal("input sent after synchronous rejection", err, written)
	}
	if err := writeJSONLPrompt(t.Context(), "source", write); err != nil || written != len("source") {
		t.Fatal("approved input not written once", err, written)
	}
}
