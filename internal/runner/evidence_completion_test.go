package runner

import (
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/domain"
)

func TestRunEvidenceFailurePreservesExplicitNoReplayOutcome(t *testing.T) {
	for _, test := range []struct {
		status, final string
		nativeError   bool
	}{
		{status: domain.CompletionTerminalFailure, final: domain.CompletionTerminalFailure, nativeError: true},
		{status: "stopped", final: "stopped"},
		{status: "succeeded", final: "failed"},
	} {
		t.Run(test.status, func(t *testing.T) {
			log, err := newEvidence(filepath.Join(t.TempDir(), "events.jsonl"), "")
			if err != nil {
				t.Fatal(err)
			}
			if err = log.file.Close(); err != nil {
				t.Fatal(err)
			}
			const nativeFailure = "explicit DSH rejection"
			completion := domain.CompleteRequest{Status: test.status, Detail: nativeFailure, Quiescent: true}
			r := Runner{}
			err = r.closeRunEvidence(log, &completion)
			if err == nil || completion.Status != test.final || !completion.Quiescent ||
				!strings.Contains(completion.Detail, "local evidence persistence failed") ||
				strings.Contains(completion.Detail, nativeFailure) != test.nativeError {
				t.Fatalf("wrong final outcome after evidence write/close failure: %+v (%v)", completion, err)
			}
		})
	}
}
