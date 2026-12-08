package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDSHPromptRejectionDistinguishesCleanupAndCallerCancellation(t *testing.T) {
	for _, test := range []struct {
		name, scenario string
		cancel         bool
		rejected       bool
	}{
		{name: "matched", scenario: "prompt-error", rejected: true},
		{name: "other request", scenario: "prompt-error-wrong-id"},
		{name: "contradictory", scenario: "prompt-error-with-result"},
		{name: "missing error code", scenario: "prompt-error-malformed"},
		{name: "caller canceled", scenario: "prompt-error", cancel: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			req := fixtureRequest(t, "dsh", test.scenario)
			req.Role = "implement"
			result, err := Execute(ctx, req, func(event Event) {
				if test.cancel && event.Type == "acp.message" && strings.Contains(string(event.Data), "synthetic prompt failure") {
					cancel()
				}
			})
			if err == nil || !result.TreeStopped || result.SessionID != "dsh-session" {
				t.Fatalf("rejection did not preserve truthful shutdown/session evidence: %+v %v", result, err)
			}
			if errors.Is(err, ErrDSHPromptRejected) != test.rejected {
				t.Fatalf("unexpected rejection classification: %v", err)
			}
			if test.rejected && (errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "synthetic prompt failure")) {
				t.Fatalf("cleanup overwrote the native error: %v", err)
			}
			if test.cancel && !errors.Is(err, context.Canceled) {
				t.Fatalf("active cancellation lost: %v", err)
			}
		})
	}
}
