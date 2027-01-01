package app

import (
	"maps"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

// Only an Owner may reverify an exact, positively stopped candidate whose
// validation was rejected for check configuration. The old Run and material
// remain unchanged. No developer dispatch or review/approval reuse.
func (s *Service) retryCandidateChecks(tx *store.Tx, a Actor, t *domain.Task) error {
	if t.State != "awaiting_integration" || t.HoldReason != "check_configuration" || t.CurrentCandidateID == "" ||
		t.CurrentRunID != "" || t.ApprovedVersion == 0 {
		return domain.Fail("conflict", "only a stopped candidate with a check configuration hold can be reverified")
	}
	if err := requireQuiescence(tx, t.ID); err != nil {
		return err
	}
	if err := goalGate(tx, t, false); err != nil {
		return err
	}
	if taskTimeExhausted(tx, *t) {
		return domain.Fail("budget", "task time allowance exhausted")
	}
	p, err := getProject(tx)
	if err != nil {
		return err
	}
	if p.Paused {
		return domain.Fail("conflict", "resume project after correcting check configuration")
	}
	var c domain.Candidate
	if err = tx.Get("candidate", t.CurrentCandidateID, &c); err != nil {
		return err
	}
	if c.TaskID != t.ID || c.State != "rejected" || c.AuthorizationVersion != t.AuthorizationVersion || c.PolicyVersion != p.PolicyVersion ||
		c.BaselineVersion != t.BaselineVersion || c.BaselineDigest != t.BaselineDigest || c.CheckPlan == nil ||
		c.CheckPlan.Digest == "" || c.CheckPlan.PolicyVersion >= p.TestPolicyVersion {
		return domain.Fail("conflict", "exact rejected candidate and newer Owner check policy required")
	}
	for _, oid := range []string{c.Commit, c.Main, c.Head, c.Base} {
		if _, err = gitops.ParseOID(oid); err != nil {
			return domain.Fail("invalid_input", "fixed candidate object identity required")
		}
	}
	var source domain.Run
	if err = tx.Get("run", c.SourceRunID, &source); err != nil {
		return err
	}
	if source.TaskID != t.ID || source.Kind != "implement" || source.State != "succeeded" || !source.Quiescent || source.FinishedAt == nil ||
		source.Head != c.Head || !candidateSourceBaseMatches(tx, source, c) || source.PolicyVersion != c.PolicyVersion || source.AuthorizationVersion != c.AuthorizationVersion ||
		source.BaselineVersion != c.BaselineVersion || source.BaselineDigest != c.BaselineDigest || source.GoalVersion != t.GoalVersion ||
		source.GoalAuthorizationVersion != t.GoalAuthorizationVersion || !maps.Equal(source.RequirementRevisions, t.RequirementRevisions) {
		return domain.Fail("conflict", "original successful stopped implementation required")
	}
	var material domain.Artifact
	if err = tx.Get("candidate_artifact", c.ID, &material); err != nil {
		return err
	}
	if material.RunID != source.ID {
		return domain.Fail("conflict", "original candidate material required")
	}
	runs, err := store.List[domain.Run](tx, "run")
	if err != nil {
		return err
	}
	var latest *domain.Run
	for i := range runs {
		r := &runs[i]
		if r.TaskID == t.ID && (latest == nil || r.Generation > latest.Generation) {
			latest = r
		}
	}
	if latest == nil || latest.Generation != t.Generation || latest.Kind != "validation" || latest.State != "failed" || !latest.Quiescent ||
		latest.FinishedAt == nil || latest.CandidateID != c.ID || latest.Base != c.Commit || latest.CheckPlanDigest != c.CheckPlan.Digest ||
		latest.PolicyVersion != p.PolicyVersion || latest.AuthorizationVersion != t.AuthorizationVersion ||
		latest.BaselineVersion != t.BaselineVersion || latest.BaselineDigest != t.BaselineDigest ||
		!checkConfigurationFailure(latest.FailureKind) {
		return domain.Fail("conflict", "latest stopped validation must match original check configuration rejection")
	}
	plan, fixed, err := fixedParameterCheckPlan(tx, c, p)
	if err != nil {
		return err
	}
	if !fixed {
		// Other suite-policy changes require conservative reselection.
		// Without Git I/O in the transaction, select all enabled merge suites.
		suites, err := store.List[domain.TestSuite](tx, "test_suite")
		if err != nil {
			return err
		}
		plan, err = mergeCheckPlan(p, suites, nil, c.Protected)
		if err != nil {
			return err
		}
	}
	if plan.Digest == c.CheckPlan.Digest {
		return domain.Fail("conflict", "check plan did not change")
	}
	if err = archiveCandidateChecks(tx, c); err != nil {
		return err
	}
	resetCandidateChecks(&c, plan)
	t.HoldReason = ""
	if err = tx.Put("candidate", c.ID, c); err != nil {
		return err
	}
	decisions, err := store.List[domain.Decision](tx, "decision")
	if err != nil {
		return err
	}
	for _, d := range decisions {
		if d.SourceKind == "task" && d.SourceID == t.ID && d.Status == "open" && d.Kind == "check_configuration" {
			d.Status = "superseded"
			d.Version++
			d.Resolution = "Owner requested fresh validation of the original candidate"
			if err = tx.Put("decision", d.ID, d); err != nil {
				return err
			}
		}
	}
	return s.audit(tx, a, "candidate.check_reverify", c.ID, latest.ID+":"+c.Commit+":"+plan.Digest)
}
