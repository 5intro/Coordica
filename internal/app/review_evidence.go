package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"regexp"
	"strings"
	"unicode/utf8"

	"coordica/internal/agent"
	"coordica/internal/domain"
	"coordica/internal/store"
)

func receiptMatchesTask(r domain.Run, t domain.Task, p domain.Project) bool {
	return r.TaskID == t.ID && r.AuthorizationVersion == t.AuthorizationVersion && r.PolicyVersion == p.PolicyVersion &&
		r.BaselineVersion == t.BaselineVersion && r.BaselineDigest == t.BaselineDigest && r.GoalVersion == t.GoalVersion &&
		r.GoalAuthorizationVersion == t.GoalAuthorizationVersion && maps.Equal(r.RequirementRevisions, t.RequirementRevisions)
}
func finishedReviewEvidence(r domain.Run) bool {
	return r.State == "succeeded" && r.Quiescent && r.FinishedAt != nil
}
func receiptEvidence(r domain.Run) *domain.ReviewRunEvidence {
	return &domain.ReviewRunEvidence{ID: r.ID, Generation: r.Generation, State: r.State, Quiescent: r.Quiescent, Base: r.Base, Head: r.Head, FinishedAt: r.FinishedAt}
}

// Build from the exact currently approved task, not from arbitrary
// review-supplied IDs. Missing and inconsistent receipts stay unknown.
func fixedReviewEvidence(tx *store.Tx, t domain.Task, p domain.Project, c *domain.Candidate) (*domain.FixedReviewEvidence, error) {
	return fixedReviewEvidenceBounded(tx, t, p, c, 20<<10, 4096)
}
func fixedReviewEvidenceBounded(tx *store.Tx, t domain.Task, p domain.Project, c *domain.Candidate, space, previewLimit int) (*domain.FixedReviewEvidence, error) {
	if c == nil {
		return nil, nil
	}
	v := &domain.FixedReviewEvidence{CandidateID: c.ID, Commit: c.Commit, SourceHead: c.Head, AuthorizationVersion: c.AuthorizationVersion, PolicyVersion: c.PolicyVersion, TestPolicyVersion: p.TestPolicyVersion, Missing: []string{}}
	if t.CurrentCandidateID != c.ID || c.TaskID != t.ID || c.AuthorizationVersion != t.AuthorizationVersion || c.PolicyVersion != p.PolicyVersion ||
		c.BaselineVersion != t.BaselineVersion || c.BaselineDigest != t.BaselineDigest {
		v.Missing = append(v.Missing, "candidate_authority_mismatch")
		return v, nil
	}
	var producer domain.Run
	if e := tx.Get("run", c.SourceRunID, &producer); e != nil && !errors.Is(e, domain.ErrNotFound) {
		return nil, e
	}
	if producer.ID == c.SourceRunID && producer.ID != "" && producer.Kind == "implement" && producer.Head == c.Head && receiptMatchesTask(producer, t, p) && finishedReviewEvidence(producer) {
		v.Source = receiptEvidence(producer)
	} else {
		v.Missing = append(v.Missing, "producer_receipt_missing_or_mismatched")
	}
	if c.CheckPlan == nil || c.CheckPlan.Digest == "" || c.CheckPlan.PolicyVersion != p.TestPolicyVersion {
		v.Missing = append(v.Missing, "check_plan_missing_or_changed")
		return v, nil
	}
	v.CheckPlanDigest = c.CheckPlan.Digest
	v.ExpectedChecks = len(c.CheckPlan.Checks)
	var validation domain.Run
	if e := tx.Get("run", c.CheckRunID, &validation); e != nil && !errors.Is(e, domain.ErrNotFound) {
		return nil, e
	}
	if validation.ID == "" || validation.ID != c.CheckRunID || validation.Kind != "validation" || validation.CandidateID != c.ID || validation.Base != c.Commit ||
		validation.CheckPlanDigest != c.CheckPlan.Digest || !receiptMatchesTask(validation, t, p) || !finishedReviewEvidence(validation) ||
		!reflect.DeepEqual(validation.CheckResults, c.Checks) || !domain.ChecksPassed(c.CheckPlan.Checks, validation.CheckResults) {
		v.Missing = append(v.Missing, "successful_validation_receipt_missing_or_mismatched")
		return v, nil
	}
	v.Validation = receiptEvidence(validation)
	// Bounded projection with known credential redaction. Full raw record
	// stays in the existing Center-only history; never grant log access to a
	// reviewer merely because a check was registered.
	remaining := space
	for i, check := range validation.CheckResults {
		entry := reviewCheckEvidence(c.CheckPlan.Checks[i], check, previewLimit)
		entry.Index = i
		raw, _ := json.Marshal(entry)
		if len(raw) > remaining {
			entry.OutputPreview = ""
			entry.PreviewIncomplete = true
			raw, _ = json.Marshal(entry)
		}
		if len(raw) > remaining {
			v.OmittedChecks++
			continue
		}
		v.Checks = append(v.Checks, entry)
		remaining -= len(raw)
	}
	return v, nil
}

var reviewBearer = regexp.MustCompile(`(?i)(?:bearer|basic)\s+[a-z0-9._~+/=:-]+`)
var reviewSecret = regexp.MustCompile(`(?i)(?:gh[pousr]_[a-z0-9_]{8,}|github_pat_[a-z0-9_]+|(?:https?://)[^\s/@]+:[^\s/@]+@|(?:authorization|token|password|api[_-]?key|secret)\s*["']?\s*[:=]\s*["']?[^\s,;]+)`)
var reviewPrivateKey = regexp.MustCompile(`(?s)-----BEGIN [^-\n]*PRIVATE KEY-----.*?(?:-----END [^-\n]*PRIVATE KEY-----|$)`)

func reviewText(text string, max int) string {
	raw, _ := json.Marshal(text)
	event := agent.SanitizeEvent(agent.Event{Data: raw})
	var v string
	if json.Unmarshal(event.Data, &v) != nil {
		return ""
	}
	v = reviewPrivateKey.ReplaceAllString(v, "[redacted private key]")
	v = reviewBearer.ReplaceAllString(v, "[redacted authorization]")
	v = reviewSecret.ReplaceAllString(v, "[redacted]")
	v = chatSecrets.ReplaceAllString(v, "[redacted]")
	v = chatPaths.ReplaceAllString(v, "[local path redacted]")
	v = chatCommands.ReplaceAllString(v, "[command redacted]")
	if len(v) > max {
		v = v[:max]
		for !utf8.ValidString(v) {
			v = v[:len(v)-1]
		}
	}
	return strings.ToValidUTF8(v, "\uFFFD")
}
func reviewCheckEvidence(plan domain.Check, result domain.CheckResult, previewLimit int) domain.ReviewCheckEvidence {
	digest := sha256.Sum256([]byte(result.Output))
	raw := result.Output
	preview := reviewText(raw, previewLimit)
	args := reviewArgs(plan.Args)
	return domain.ReviewCheckEvidence{Name: reviewText(result.Name, 512), Command: reviewText(plan.Command, 1024), Args: args, Passed: result.Passed, ExitCode: result.ExitCode,
		OutputPreview: preview, StoredOutputSHA256: hex.EncodeToString(digest[:]), StoredOutputBytes: len(raw), PreviewIncomplete: preview != raw, CaptureMayBeTruncated: len(raw) >= 256<<10}
}

func reviewArgs(source []string) []string {
	args := []string{}
	redactNext := false
	for _, a := range source {
		if redactNext {
			args = append(args, "[redacted]")
			redactNext = false
			continue
		}
		low := strings.ToLower(a)
		for _, flag := range []string{"--token", "--password", "--secret", "--api-key", "--apikey", "--authorization", "--access-token", "--refresh-token"} {
			if low == flag {
				redactNext = true
			}
		}
		args = append(args, reviewText(a, 1024))
	}
	return args
}
func redactReviewChecks(checks []domain.Check) []domain.Check {
	if checks == nil {
		return nil
	}
	out := append([]domain.Check{}, checks...)
	for i := range out {
		out[i].Command = reviewText(out[i].Command, 1024)
		out[i].Args = reviewArgs(out[i].Args)
	}
	return out
}
func withoutRawReviewOutputs(checks []domain.CheckResult) []domain.CheckResult {
	if checks == nil {
		return nil
	}
	out := append([]domain.CheckResult{}, checks...)
	for i := range out {
		out[i].Output = ""
	}
	return out
}
func sanitizeReviewAssignment(a *domain.Assignment) {
	if a.Run.Kind != "review" {
		return
	}
	if a.Candidate != nil {
		copy := *a.Candidate
		copy.Checks = withoutRawReviewOutputs(copy.Checks)
		if copy.NodeDelivery != nil {
			d := *copy.NodeDelivery
			d.Checks = withoutRawReviewOutputs(d.Checks)
			copy.NodeDelivery = &d
		}
		if copy.CheckPlan != nil {
			p := *copy.CheckPlan
			p.Checks = redactReviewChecks(p.Checks)
			copy.CheckPlan = &p
		}
		a.Candidate = &copy
	}
	a.Project.Checks = redactReviewChecks(a.Project.Checks)
	if a.Baseline != nil {
		b := *a.Baseline
		b.Checks = redactReviewChecks(b.Checks)
		a.Baseline = &b
	}
	if a.FailureContext != nil {
		f := *a.FailureContext
		f.CheckResults = withoutRawReviewOutputs(f.CheckResults)
		f.SourceChecks = redactReviewChecks(f.SourceChecks)
		f.ExecutionDetail = reviewText(f.ExecutionDetail, 4096)
		a.FailureContext = &f
	}
}

// The runner already got Candidate metadata; don't also send the raw saved
// outputs from that field on a review assignment.
func attachFixedReviewEvidence(tx *store.Tx, a *domain.Assignment) error {
	if a.Run.Kind != "review" || a.Candidate == nil {
		return nil
	}
	projection, err := fixedReviewEvidence(tx, a.Task, a.Project, a.Candidate)
	if err != nil {
		return err
	}
	a.ReviewEvidence = projection
	sanitizeReviewAssignment(a)
	return nil
}

// ReadReviewEvidenceFile never accepts a task, candidate, path, or source Run
// from the caller. The authenticated current review lease alone determines
// exactly which successful Center receipt can be projected.
func (s *Service) ReadReviewEvidenceFile(ctx context.Context, actor Actor, id string) (domain.ReviewEvidenceFile, error) {
	var out domain.ReviewEvidenceFile
	err := s.DB.View(ctx, func(tx *store.Tx) error {
		if _, err := nodeConsoleActor(tx, actor); err != nil {
			return err
		}
		var r domain.Run
		if err := tx.Get("run", id, &r); err != nil {
			return err
		}
		if r.NodeID != actor.NodeID || r.Kind != "review" || r.State != "running" || !s.Now().Before(r.LeaseUntil) || !s.Now().Before(r.Deadline) {
			return domain.Fail("forbidden", "仅当前有效的独立审查执行可读取证据")
		}
		var t domain.Task
		if err := tx.Get("task", r.TaskID, &t); err != nil {
			return err
		}
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		if t.CurrentRunID != r.ID || t.Generation != r.Generation || t.CurrentCandidateID != r.CandidateID || !receiptMatchesTask(r, t, p) || p.Paused || t.HoldReason != "" || t.State != "awaiting_integration" || t.ApprovedVersion == 0 {
			return domain.Fail("forbidden", "原审查授权已失效")
		}
		if err = baselineRun(tx, r); err != nil {
			return err
		}
		if err = goalGate(tx, &t, false); err != nil {
			return err
		}
		if err = requirementTaskGate(tx, t); err != nil {
			return err
		}
		var c domain.Candidate
		if err = tx.Get("candidate", r.CandidateID, &c); err != nil {
			return err
		}
		if c.Commit != r.Base || c.State != "reviewing" || c.Review != nil || !candidateAuthority(tx, t, p, c) || c.ReviewRules != nil && c.ReviewRules.Digest != r.ReviewRulesDigest {
			return domain.Fail("forbidden", "固定候选或审查授权已变化")
		}
		v, err := fixedReviewEvidenceBounded(tx, t, p, &c, domain.MaxReviewEvidenceFileBytes-(16<<10), 256<<10)
		if err != nil {
			return err
		}
		if v == nil || v.Source == nil || v.Validation == nil || len(v.Missing) != 0 {
			return domain.Fail("conflict", "固定生产及验证回执不可核对")
		}
		out = domain.ReviewEvidenceFile{ReviewRunID: r.ID, Generation: r.Generation, Evidence: *v}
		raw, err := json.Marshal(out)
		if err != nil {
			return err
		}
		if len(raw) > domain.MaxReviewEvidenceFileBytes {
			return domain.Fail("context_limit", "扩展审查证据超过上限")
		}
		return nil
	})
	return out, err
}
