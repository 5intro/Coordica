package app

import (
	"coordica/internal/domain"
	"coordica/internal/store"
)

// only source runs owned by the authenticated Runner permit candidate metadata.
// No raw review findings, test output, or unshared private document text is exported.
func runnerReceipts(tx *store.Tx, projectID string, snapshot domain.NodeSnapshot) (*domain.RunnerWorkbenchReceipts, error) {
	out := &domain.RunnerWorkbenchReceipts{Reviews: []domain.RunnerReviewReceipt{}, Documents: []domain.RunnerDocumentReceipt{}, Tests: []domain.RunnerTestReceipt{}}
	ownRuns := map[string]domain.Run{}
	for _, run := range snapshot.Runs {
		ownRuns[run.ID] = run
		if run.TestReport != nil {
			out.Tests = append(out.Tests, runnerTestReceipt(run.ID, run.TaskID, run.TestReport.Commit, run.TestReport.Checks))
		} else if len(run.CheckResults) > 0 {
			out.Tests = append(out.Tests, runnerTestReceipt(run.ID, run.TaskID, run.Head, run.CheckResults))
		}
	}
	candidates, err := store.List[domain.Candidate](tx, "candidate")
	if err != nil {
		return nil, err
	}
	for _, c := range candidates {
		run, ok := ownRuns[c.SourceRunID]
		if !ok || c.TaskID != run.TaskID {
			continue
		}
		receipt := domain.RunnerReviewReceipt{ID: c.ID, TaskID: c.TaskID, State: c.State, Commit: c.Commit}
		if c.Review != nil && c.Review.Candidate == c.Commit {
			receipt.Verdict = c.Review.Verdict
		}
		out.Reviews = append(out.Reviews, receipt)
		if len(c.Checks) > 0 {
			out.Tests = append(out.Tests, runnerTestReceipt(c.ID, c.TaskID, c.Commit, c.Checks))
		}
	}
	ownRequirements := map[string]bool{}
	for _, requirement := range snapshot.Requirements {
		ownRequirements[requirement.ID] = true
	}
	docs, err := store.List[domain.DocumentProposal](tx, "document_proposal")
	if err != nil {
		return nil, err
	}
	for _, doc := range docs {
		if doc.ProjectID == projectID && ownRequirements[doc.Source.ID] && doc.State == "accepted" &&
			doc.Decision != nil && doc.Digest == proposalDigest(doc) {
			out.Documents = append(out.Documents, domain.RunnerDocumentReceipt{ID: doc.ID, RequirementID: doc.Source.ID,
				Title: redacted(doc.Title), Version: doc.Decision.DocumentVersion})
		}
	}
	out.SharedDocuments, err = runnerSharedDocuments(tx, projectID, snapshot.Node.ID)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func runnerTestReceipt(id, taskID, commit string, checks []domain.CheckResult) domain.RunnerTestReceipt {
	receipt := domain.RunnerTestReceipt{ID: id, TaskID: taskID, Commit: commit}
	for _, check := range checks {
		if check.Passed {
			receipt.Passed++
		} else {
			receipt.Failed++
		}
	}
	return receipt
}
