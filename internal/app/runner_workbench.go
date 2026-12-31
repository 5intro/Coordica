package app

import (
	"errors"
	"fmt"
	"sort"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// only source runs owned by the authenticated Runner permit candidate metadata.
// No raw review findings, test output, or unshared private document text is exported.
func runnerReceipts(tx *store.Tx, projectID string, snapshot domain.NodeSnapshot) (*domain.RunnerWorkbenchReceipts, error) {
	out := &domain.RunnerWorkbenchReceipts{ClaimedRequirements: []domain.RunnerClaimedRequirement{}, Reviews: []domain.RunnerReviewReceipt{}, Documents: []domain.RunnerDocumentReceipt{}, Tests: []domain.RunnerTestReceipt{}}
	ownRuns := map[string]domain.Run{}
	claimedRevisions := map[string]bool{}
	// Most recent exact granting Run witnesses duplicate task/revision pairs.
	runs := append([]domain.Run(nil), snapshot.Runs...)
	sort.SliceStable(runs, func(i, j int) bool {
		if runs[i].Generation != runs[j].Generation {
			return runs[i].Generation > runs[j].Generation
		}
		return runs[i].StartedAt.After(runs[j].StartedAt)
	})
	for _, run := range runs {
		ownRuns[run.ID] = run
		if err := appendClaimedRequirements(tx, out, run, claimedRevisions); err != nil {
			return nil, err
		}
		if run.Kind == "review" && run.CandidateID != "" {
			receipt, err := ownReviewReceipt(tx, run)
			if err != nil {
				return nil, err
			}
			out.Reviews = append(out.Reviews, receipt)
		}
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
		receipt := domain.RunnerReviewReceipt{ID: c.ID, RunID: run.ID, CandidateID: c.ID, TaskID: c.TaskID, State: c.State, Commit: c.Commit}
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

// Never infer legacy requirement scope from the latest Task relation. Only the
// actual committed Run's fixed requirement map and saved exact revision count.
func appendClaimedRequirements(tx *store.Tx, out *domain.RunnerWorkbenchReceipts, run domain.Run, seen map[string]bool) error {
	ids := make([]string, 0, len(run.RequirementRevisions))
	for id := range run.RequirementRevisions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		revision := run.RequirementRevisions[id]
		if id == "" || revision < 1 {
			continue
		}
		key := fmt.Sprintf("%s/%s/%d", run.TaskID, id, revision)
		if seen[key] {
			continue
		}
		var saved domain.RequirementRevision
		if err := tx.Get("requirement_revision", requirementRevisionID(id, revision), &saved); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				continue
			}
			return err
		}
		req := saved.Requirement
		if req.ID != id || domain.RequirementRevisionNumber(req) != revision || !domain.RequirementActive(req) ||
			domain.ValidateRequirementProposal(domain.RequirementProposal{Title: req.Title, Body: req.Body}) != nil {
			continue
		}
		seen[key] = true
		out.ClaimedRequirements = append(out.ClaimedRequirements, domain.RunnerClaimedRequirement{
			RunID: run.ID, TaskID: run.TaskID, RequirementID: id, ContentRevision: revision, State: req.State, Title: req.Title, Body: req.Body})
	}
	return nil
}

func ownReviewReceipt(tx *store.Tx, run domain.Run) (domain.RunnerReviewReceipt, error) {
	// A reviewer may have a different source implementation node. The
	// own review Run is its own exact evidence, without exposing the other
	// node's current candidate details or raw review text.
	out := domain.RunnerReviewReceipt{ID: run.ID, RunID: run.ID, CandidateID: run.CandidateID, TaskID: run.TaskID, State: run.State, Commit: run.Base}
	var saved domain.Review
	if err := tx.Get("review_receipt", run.ID, &saved); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return out, nil
		}
		return out, err
	}
	var candidateID string
	if err := tx.Get("review_source_candidate", run.ID, &candidateID); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return out, nil
		}
		return out, err
	}
	if saved.RunID == run.ID && saved.Candidate == run.Base && candidateID == run.CandidateID && saved.RulesDigest == run.ReviewRulesDigest {
		switch saved.Verdict {
		case "approve", "changes_requested", "blocked":
			out.Verdict = saved.Verdict
		}
	}
	return out, nil
}
