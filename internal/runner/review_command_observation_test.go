package runner

import (
	"coordica/internal/agent"
	"coordica/internal/domain"
	"encoding/json"
	"strings"
	"testing"
)

func TestObservedReviewNodeCommandDistinguishesPreparationAndAssertions(t *testing.T) {
	for _, tc := range []struct {
		command, out      string
		exit              int
		result, assertion string
	}{
		{"node --test src/widget.test.js", "Error: EPERM: operation not permitted, lstat 'C:\\Users\\SECRET_USER'\n at Module._resolveFilename\nNode.js v22.11.0", 1, "preparation_failed", "not_observed"},
		{"node --preserve-symlinks --test src/widget.test.js", "TAP version 13\nok 1 fixture\n# tests 1\n", 0, "command_passed", "test_cases_reported"},
		{"node --test src/widget.test.js", "AssertionError: expected true\nnot ok 1", 1, "assertion_failed", "assertion_error_reported"},
		{"node --test src/widget.test.js", "", 0, "output_missing", "unknown"},
	} {
		b, _ := json.Marshal(map[string]any{"item": map[string]any{"type": "command_execution", "command": tc.command, "aggregated_output": tc.out, "exit_code": tc.exit}})
		v, ok := observeReviewCommand(agent.Event{Type: "item.completed", Data: b}, `C:\Users\SECRET_USER\repo`)
		if !ok || v.Result != tc.result || v.AssertionEvidence != tc.assertion || domain.ValidateReviewCommandObservations([]domain.ReviewCommandObservation{v}) != nil {
			t.Fatal(v, ok)
		}
		if tc.result == "preparation_failed" && v.PathCategory != "parent_resolution" {
			t.Fatal("parent category not verified", v)
		}
		b, _ = json.Marshal(v)
		if strings.Contains(string(b), "SECRET_USER") {
			t.Fatal("raw private path leaked")
		}
		if len(v.ExactTestArgs) == 0 {
			t.Fatal("safe direct test argv missing")
		}
		if strings.Contains(tc.command, "preserve-symlinks") && !strings.Contains(string(b), "--preserve-symlinks") {
			t.Fatal("compat argument not distinguished")
		}
	}
}
