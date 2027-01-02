package app

import (
	"errors"
	"strings"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func applyCandidateReview(tx *store.Tx, s *Service, t *domain.Task, r domain.Run, c *domain.Candidate, review domain.Review) error {
	review.RunID = r.ID
	if strings.TrimSpace(review.Summary) == "" || review.Findings == nil {
		return domain.Fail("invalid_input", "review summary and findings are required")
	}
	if review.Verdict != "approve" && review.Verdict != "changes_requested" && review.Verdict != "blocked" {
		return domain.Fail("invalid_input", "unknown review verdict")
	}
	if err := domain.ValidateRecoveryHint(review.Recovery, review.Verdict); err != nil {
		return err
	}
	if r.ReviewContractVersion == domain.ReviewContractVersion {
		if c.ReviewRules == nil || r.ReviewRulesDigest != c.ReviewRules.Digest {
			return domain.Fail("rules_changed", "review rules no longer match its assignment")
		}
		if err := domain.ValidateStructuredReview(review, r.ReviewRulesDigest); err != nil {
			return err
		}
	} else if c.ReviewRules != nil || review.RulesDigest != "" || len(review.Issues) > 0 || len(review.Resolutions) > 0 {
		return domain.Fail("invalid_result", "structured review requires an explicitly negotiated contract")
	}
	if err := (ReviewIssues{Service: s}).record(tx, *t, r, *c, review); err != nil {
		return err
	}
	// A later re-review may replace candidate.Review; retain every validated
	// receipt under its immutable source Run in the same transaction.
	if err := saveReviewReceipt(tx, r, review); err != nil {
		return err
	}
	c.Review = &review
	c.Version++
	if review.Verdict == "approve" {
		c.State = "validating"
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		if c.CheckPlan != nil && c.CheckPlan.PolicyVersion == p.TestPolicyVersion && domain.ChecksPassed(candidateChecks(p, *c), c.Checks) && c.CheckRunID != "" {
			c.State = "ready_to_land"
			if held, err := candidatePublicationHeld(tx, p, *c); err != nil {
				return err
			} else if held {
				reviewOnlyCandidate(t, c)
			}
		}
		return nil
	}
	if err := preserveInvalidatedDeliveryWitness(tx, *c); err != nil {
		return err
	}
	c.State, c.Detail = "rejected", review.Summary
	settings, err := automation(tx)
	if err != nil {
		return err
	}
	// Missing external receipts are not code defects. A successful completion
	// can schedule a bounded independent review of exactly the same C.
	if evidenceOnlyReview(&review) {
		if err = retryEvidenceCandidate(tx, s, Actor{ID: "center"}, t, c, r, "", review.Recovery.Reason); err == nil {
			return nil
		}
		var problem *domain.Error
		if !errors.As(err, &problem) {
			return err
		}
		c.Detail = "证据复审未安排：" + err.Error() + "；原候选及审查记录保留"
	}
	// A mixed review explicitly requesting code changes has real issues;
	// preserve the evidence hint for the next fixed-C review instead of
	// letting it replace the authorized code-repair cycle.
	if review.Recovery != nil && review.Recovery.Category == "evidence_missing" && review.Verdict == "changes_requested" && len(review.Issues) > 0 {
		queueRepair(t, c, true)
		return nil
	}
	// A concrete, structured product defect wholly inside the existing
	// approved write scope does not need another Leader consultation.
	// Queue the original fixed candidate, never a broader follow-up task.
	if settings.Enabled {
		scoped, err := scopedProductDefect(tx, *t, review)
		if err != nil {
			return err
		}
		if scoped && t.Repairs < t.MaxRepairs && !taskTimeExhausted(tx, *t) {
			queueRepair(t, c, true)
			return nil
		}
	}
	if review.Recovery != nil && t.GoalVersion != 0 && settings.Enabled {
		t.HoldReason, t.CurrentRunID = "failure_assessment", ""
	} else {
		queueRepair(t, c, review.Verdict == "changes_requested")
	}
	return nil
}

// A hint by itself is not a repair diagnosis. Every structured finding must
// identify a concrete, currently authorized, unprotected repository path.
// Missing evidence, test/contract errors and uncertain locations retain the
// existing Leader assessment path.
func scopedProductDefect(tx *store.Tx, t domain.Task, v domain.Review) (bool, error) {
	if v.Verdict != "changes_requested" || v.Recovery == nil || v.Recovery.Category != "product_defect" || v.RulesDigest == "" || len(v.Issues) == 0 {
		return false, nil
	}
	scope, err := gitops.NewScope(t.AllowedPaths, nil)
	if err != nil {
		return false, nil
	}
	for _, finding := range v.Issues {
		path := finding.Path
		if gitops.ValidatePath(path) != nil || strings.ContainsAny(path, "*?[") || !scope.Check([]string{path}).Allowed {
			return false, nil
		}
		if err := validateTaskScope(tx, []string{path}); err != nil {
			var problem *domain.Error
			if errors.As(err, &problem) {
				return false, nil
			}
			return false, err
		}
	}
	return true, nil
}
