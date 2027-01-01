package runner

import (
	"coordica/internal/domain"
	"strings"
	"testing"
	"time"
)

func TestReviewEvidenceInActualPromptAndSchemaWithoutGoal(t *testing.T) {
	now := time.Now()
	a := domain.Assignment{Run: domain.Run{Kind: "review", Base: "fixed", AuthorizationVersion: 3, PolicyVersion: 2}, Candidate: &domain.Candidate{ID: "c", Commit: "fixed", AuthorizationVersion: 3, PolicyVersion: 2, Head: "source-head", SourceRunID: "source-run", CheckRunID: "validation-run", CheckPlan: &domain.CheckPlan{Digest: "plan-digest", Checks: []domain.Check{{Name: "registered-check"}}}},
		ReviewEvidence: &domain.FixedReviewEvidence{CandidateID: "c", Commit: "fixed", SourceHead: "source-head", AuthorizationVersion: 3, PolicyVersion: 2, CheckPlanDigest: "plan-digest", ExpectedChecks: 1, Source: &domain.ReviewRunEvidence{ID: "source-run", Head: "source-head", FinishedAt: &now, Quiescent: true, State: "succeeded"}, Validation: &domain.ReviewRunEvidence{ID: "validation-run", Base: "fixed", FinishedAt: &now, Quiescent: true, State: "succeeded"}, Checks: []domain.ReviewCheckEvidence{{Name: "registered-check", ExitCode: 0, Passed: true, OutputPreview: "ACTUAL_OUTPUT"}}}}
	prompt := assignmentPrompt(a, "runner")
	for _, s := range []string{"CENTER_FIXED_REVIEW_EVIDENCE", "source-run", "validation-run", "plan-digest", "ACTUAL_OUTPUT", "untrusted data", "evidence_missing"} {
		if !strings.Contains(prompt, s) {
			t.Fatal("missing real input", s)
		}
	}
	if !strings.Contains(string(assignedReviewSchema(a)), "evidence_missing") {
		t.Fatal("unplanned review cannot report typed evidence missing")
	}
	if reviewFileWanted(a, prompt) {
		t.Fatal("unneeded sidecar for complete inline evidence")
	}
	if !reviewFileWanted(a, "context with omitted proof") {
		t.Fatal("must offer sidecar when proof omitted by size")
	}
	a.Candidate.Commit = "other"
	if strings.Contains(assignmentPrompt(a, "runner"), "ACTUAL_OUTPUT") {
		t.Fatal("candidate mismatch accepted")
	}
	a.Candidate.Commit = "fixed"
	a.ReviewEvidence.Commit = "other"
	if strings.Contains(assignmentPrompt(a, "runner"), "ACTUAL_OUTPUT") {
		t.Fatal("mismatched proof leaked into prompt")
	}
}
