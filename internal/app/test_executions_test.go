package app

import (
	"strings"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/nodedelivery"
)

func TestExecutionHistoryExactEvidenceAndNoDoubleCounting(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	sha := strings.Repeat("a", 40)
	checks := []domain.CheckResult{{Name: "lint", Passed: true, ExitCode: 0, Output: "actual stdout"}}
	runs := []domain.Run{
		{ID: "r1", TaskID: "t1", NodeID: "center", Kind: "validation", CandidateID: "c1", Base: sha, State: "succeeded", Quiescent: true, FinishedAt: &now, CheckResults: checks},
		{ID: "r2", TaskID: "t2", NodeID: "center", Kind: "verification", State: "failed", Quiescent: true, FinishedAt: &now, TestReport: &domain.TestReport{Commit: sha, SuiteID: "s1", Checks: []domain.CheckResult{{Name: "unit", Passed: true, ExitCode: 1}}}},
		{ID: "queued", Kind: "verification", TestReport: &domain.TestReport{Commit: sha}},
		{ID: "uncertain", TaskID: "t3", NodeID: "n1", Kind: "implement", Head: sha, State: "lost", CheckResults: checks},
	}
	cs := []domain.Candidate{{ID: "c1", TaskID: "t1", Commit: sha, CheckRunID: "r1", Checks: checks},
		{ID: "legacy", TaskID: "t4", Commit: sha, Checks: checks}}
	g := nodedelivery.Grant{ProjectID: "p", DeliveryID: "d1", TaskID: "t1", NodeID: "n1", RunID: "impl", CandidateID: "c1",
		Spec: domain.PullRequestSpec{Head: sha}, Checks: []domain.Check{{Name: "lint"}}}
	b := nodeDeliveryBinding{Grant: g, TestObservedAt: now, LastReceipt: &nodedelivery.Receipt{Grant: g, Stage: "branch_pending", Evidence: &nodedelivery.Evidence{Quiescent: true, Head: sha, SelfReview: "reviewed", Checks: []domain.CheckResult{{Name: "lint", Passed: true}}}}}
	bad := b
	bad.Grant.ProjectID = "another"
	got := executionRecords("p", runs, cs, []nodeDeliveryBinding{b, b, bad})
	if len(got) != 5 {
		t.Fatalf("expected five actual records, got %#v", got)
	}
	m := map[string]domain.TestExecution{}
	for _, v := range got {
		m[v.ID] = v
	}
	if m["run:r1"].Result != "passed" || m["run:r1"].Checks[0].Output != "actual stdout" || m["run:r2"].Result != "failed" ||
		m["run:uncertain"].Result != "unknown" || m["candidate:legacy"].Execution != "unknown" ||
		m["candidate:legacy"].CompletedAt != nil || m["delivery:d1"].Result != "passed" || m["delivery:d1"].ObservedAt == nil {
		t.Fatalf("wrong evidence %#v", m)
	}
}

func TestDeliveryFailedStageNeverReportedPassed(t *testing.T) {
	sha := strings.Repeat("a", 40)
	g := nodedelivery.Grant{ProjectID: "p", DeliveryID: "d", TaskID: "t", NodeID: "node", RunID: "r", Spec: domain.PullRequestSpec{Head: sha}, Checks: []domain.Check{{Name: "lint"}}}
	b := nodeDeliveryBinding{Grant: g, LastReceipt: &nodedelivery.Receipt{Grant: g, Stage: "test_failed", Evidence: &nodedelivery.Evidence{Head: sha, Quiescent: true, SelfReview: "reviewed", Checks: []domain.CheckResult{{Name: "lint", Passed: true, ExitCode: 0}}}}}
	v, ok := deliveryTestExecution("p", b)
	if !ok || v.Execution != "failed" || v.Result != "failed" || !v.Checks[0].Passed {
		t.Fatal(v, ok)
	}
	b.LastReceipt.Stage = "test_pending"
	v, ok = deliveryTestExecution("p", b)
	if !ok || v.Result == "passed" {
		t.Fatal("pending misreported as passed", v)
	}
	b.LastReceipt.Stage = "branch_pending"
	v, ok = deliveryTestExecution("p", b)
	if !ok || v.Result != "passed" {
		t.Fatal("confirmed success lost", v)
	}
}
