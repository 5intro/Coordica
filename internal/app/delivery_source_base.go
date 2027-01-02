package app

import (
	"encoding/hex"
	"errors"
	"maps"
	"reflect"
	"strconv"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

// Base is the issued input of this Run. A verified P118 continuation uses
// the stopped original node's saved Head as that input; DeliveryBase records
// the original cumulative scope. Only accept this difference if the exact
// previous stopped Run and its archived accepted material receipt exist.
func candidateSourceBaseMatches(tx *store.Tx, source domain.Run, c domain.Candidate) bool {
	_, ok := candidateSourceBaseProof(tx, source, c)
	return ok
}

func candidateSourceBaseProof(tx *store.Tx, source domain.Run, c domain.Candidate) ([]any, bool) {
	if source.Base == c.Base {
		// A revision-bound C cannot be relabeled as the cumulative M just
		// because the two fields on the new candidate happen to match.
		if _, revised, err := revisedAcceptancePreparationInput(tx, source, c); revised {
			if err != nil {
				return nil, false
			}
			proof, err := revisedRepairBaseProof(tx, source, c, false)
			return proof, err == nil
		}
		return nil, true
	}
	if proof, ok := ordinaryRepairSourceBaseProof(tx, source, c); ok {
		return proof, true
	}
	if proof, err := revisedRepairBaseProof(tx, source, c, false); err == nil {
		return proof, true
	}
	if source.Kind != "implement" || source.TaskID != c.TaskID || source.Head != c.Head ||
		source.DeliveryOutcomeVersion != domain.DeliveryOutcomeContractVersion ||
		source.DeliveryOutcome == nil || source.DeliveryOutcome.Outcome != "delivered" ||
		source.DeliveryBase != c.Base || source.DeliveryBase == "" || source.Generation < 2 ||
		len(source.FixedHandoffDigest) != 64 {
		return nil, false
	}
	if _, err := hex.DecodeString(source.FixedHandoffDigest); err != nil {
		return nil, false
	}
	for _, oid := range []string{source.Base, source.Head, source.DeliveryBase} {
		if _, err := gitops.ParseOID(oid); err != nil {
			return nil, false
		}
	}
	runs, err := store.List[domain.Run](tx, "run")
	if err != nil {
		return nil, false
	}
	var prior *domain.Run
	for i := range runs {
		r := &runs[i]
		if r.TaskID == source.TaskID && r.Generation == source.Generation-1 {
			if prior != nil {
				return nil, false
			}
			prior = r
		}
	}
	if prior == nil || prior.Kind != "implement" || prior.NodeID != source.NodeID || prior.Head != source.Base ||
		!prior.Quiescent || prior.FinishedAt == nil || (prior.State != "succeeded" && prior.State != "failed" && prior.State != "stopped") ||
		prior.AuthorizationVersion != source.AuthorizationVersion || prior.PolicyVersion != source.PolicyVersion ||
		prior.BaselineVersion != source.BaselineVersion || prior.BaselineDigest != source.BaselineDigest ||
		prior.GoalVersion != source.GoalVersion || prior.GoalAuthorizationVersion != source.GoalAuthorizationVersion ||
		!maps.Equal(prior.RequirementRevisions, source.RequirementRevisions) {
		return nil, false
	}
	var history domain.DeliveryOutcomeStatus
	if err = tx.Get("delivery_outcome_history", prior.ID, &history); err != nil {
		return nil, false
	}
	if !history.Holding || history.SourceRunID != prior.ID || history.OriginalNodeID != source.NodeID ||
		history.Head != source.Base || history.Base != prior.Base ||
		history.ArtifactState != "accepted" || history.ArtifactID == "" {
		return nil, false
	}
	priorMain, inputProof, ok := deliveryFrozenMainProof(tx, *prior, history, 0)
	if !ok || priorMain != source.DeliveryBase || (source.DeliveryMain != "" && source.DeliveryMain != priorMain) {
		return nil, false
	}
	var artifact domain.Artifact
	if err = tx.Get("artifact", history.ArtifactID, &artifact); err != nil {
		return nil, false
	}
	if artifact.ID != history.ArtifactID || artifact.RunID != prior.ID || artifact.Size <= 0 || artifact.Size > gitops.MaxBundleBytes || len(artifact.SHA256) != 64 || artifact.ID != prior.ID+"_"+artifact.SHA256 {
		return nil, false
	}
	if _, err = hex.DecodeString(artifact.SHA256); err != nil {
		return nil, false
	}
	return append([]any{*prior, history, artifact}, inputProof...), true
}

// A same-authority source repair starts at the rejected fixed C but delivers
// the complete M..H task diff. The earlier rejected candidate and its actual
// production and review receipts prove this exception. Scope revisions,
// cross-node handoffs and revised acceptance are intentionally not inferred
// from a coincidentally matching commit: their authority is distinct.
func ordinaryRepairSourceBaseProof(tx *store.Tx, source domain.Run, c domain.Candidate) ([]any, bool) {
	return ordinaryRepairBaseProof(tx, source, c, false)
}

func ordinaryRepairBaseProof(tx *store.Tx, source domain.Run, c domain.Candidate, held bool) ([]any, bool) {
	stopped := finishedReviewEvidence(source)
	if held {
		stopped = source.Quiescent && source.FinishedAt != nil &&
			(source.State == "succeeded" || source.State == "failed" || source.State == "stopped")
	}
	if source.ID == "" || source.ID != c.SourceRunID ||
		source.Kind != "implement" || source.TaskID != c.TaskID || source.Head != c.Head ||
		!stopped || source.CandidateID == "" || source.CandidateID == c.ID ||
		source.DeliveryBase != "" || source.FixedHandoffDigest != "" ||
		source.Generation < 2 || source.NodeID == "" ||
		source.AuthorizationVersion != c.AuthorizationVersion || source.PolicyVersion != c.PolicyVersion ||
		source.BaselineVersion != c.BaselineVersion || source.BaselineDigest != c.BaselineDigest {
		return nil, false
	}
	var prior domain.Candidate
	if err := tx.Get("candidate", source.CandidateID, &prior); err != nil ||
		prior.ID != source.CandidateID || prior.Version < 2 ||
		prior.State != "rejected" || prior.TaskID != c.TaskID ||
		prior.SourceRunID == source.ID || prior.Commit != source.Base || prior.Main != c.Base ||
		prior.AuthorizationVersion != source.AuthorizationVersion || prior.PolicyVersion != source.PolicyVersion ||
		prior.BaselineVersion != source.BaselineVersion || prior.BaselineDigest != source.BaselineDigest ||
		prior.Review == nil || prior.Review.Candidate != prior.Commit ||
		(prior.Review.Verdict != "changes_requested" && prior.Review.Verdict != "blocked") ||
		prior.Review.RunID == "" || prior.Review.RunID == source.ID ||
		prior.CreatedAt.After(source.StartedAt) {
		return nil, false
	}
	for _, oid := range []string{c.Base, c.Head, prior.Base, prior.Head, prior.Commit, prior.Main} {
		if _, err := gitops.ParseOID(oid); err != nil {
			return nil, false
		}
	}
	// The persisted current task/project and caller enforce present authority.
	// Both earlier actual receipts must independently match this same Run
	// authority and predate it. Generation ordering avoids stale/cyclic input.
	var task domain.Task
	p, err := getProject(tx)
	if err != nil || tx.Get("task", c.TaskID, &task) != nil || !receiptMatchesTask(source, task, p) || task.Repairs == 0 {
		return nil, false
	}
	var production, review domain.Run
	if tx.Get("run", prior.SourceRunID, &production) != nil ||
		tx.Get("run", prior.Review.RunID, &review) != nil ||
		production.ID != prior.SourceRunID || production.Kind != "implement" ||
		production.NodeID != source.NodeID || production.Head != prior.Head ||
		!finishedReviewEvidence(production) || !receiptMatchesTask(production, task, p) ||
		review.ID != prior.Review.RunID || review.Kind != "review" || review.CandidateID != prior.ID ||
		review.Base != prior.Commit || !finishedReviewEvidence(review) || !receiptMatchesTask(review, task, p) ||
		production.Generation >= review.Generation || review.Generation >= source.Generation ||
		production.FinishedAt.After(review.StartedAt) || review.FinishedAt.After(source.StartedAt) {
		return nil, false
	}
	var archived domain.Review
	var reviewedCandidate string
	if tx.Get("review_receipt", review.ID, &archived) != nil ||
		!reflect.DeepEqual(archived, *prior.Review) ||
		tx.Get("review_source_candidate", review.ID, &reviewedCandidate) != nil || reviewedCandidate != prior.ID {
		return nil, false
	}
	var ar, recorded domain.Artifact
	if tx.Get("candidate_artifact", prior.ID, &ar) != nil ||
		ar.RunID != production.ID || ar.Size <= 0 || ar.Size > gitops.MaxBundleBytes ||
		len(ar.SHA256) != 64 || ar.ID != production.ID+"_"+ar.SHA256 ||
		tx.Get("artifact", ar.ID, &recorded) != nil || !reflect.DeepEqual(recorded, ar) {
		return nil, false
	}
	_, err = hex.DecodeString(ar.SHA256)
	return []any{prior, production, review, archived, reviewedCandidate, ar, recorded}, err == nil
}

// Acceptance revision changes exactly one authority. Its immutable versioned
// receipt (not the mutable latest-input pointer, or a matching commit alone)
// is the separate grant to use the rejected C at old authority under the
// revised task contract. Require the original developer and archived stopped
// production/review receipts. Do not infer a scope or cross-node handoff here.
func revisedRepairBaseProof(tx *store.Tx, source domain.Run, c domain.Candidate, held bool) ([]any, error) {
	conflict := func(msg string) ([]any, error) { return nil, domain.Fail("candidate_changed", msg) }
	missing := func(msg string) ([]any, error) { return nil, domain.Fail("source_evidence_missing", msg) }
	stop := func(msg string) ([]any, error) { return nil, domain.Fail("quiescence", msg) }
	if source.ID == "" || source.ID != c.SourceRunID || source.Kind != "implement" ||
		source.TaskID != c.TaskID || source.Head != c.Head || source.CandidateID == "" ||
		source.CandidateID == c.ID || source.NodeID == "" || source.DeliveryBase != "" ||
		source.FixedHandoffDigest != "" || source.Generation < 2 || source.AuthorizationVersion < 2 ||
		source.AuthorizationVersion != c.AuthorizationVersion || source.PolicyVersion != c.PolicyVersion ||
		source.BaselineVersion != c.BaselineVersion || source.BaselineDigest != c.BaselineDigest ||
		(source.DeliveryMain != "" && source.DeliveryMain != c.Base) {
		return conflict("返修执行与固定候选或冻结主干标识不一致")
	}
	stopped := finishedReviewEvidence(source)
	if held {
		stopped = source.Quiescent && source.FinishedAt != nil &&
			(source.State == "succeeded" || source.State == "failed" || source.State == "stopped")
	}
	if !stopped {
		return stop("尚未核对本次执行的可靠停止回执")
	}
	var revision taskAcceptanceRevision
	if err := tx.Get("task_acceptance_revision", source.TaskID+"_"+strconv.FormatInt(source.AuthorizationVersion, 10), &revision); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return missing("缺少该授权版本的不可变验收修订记录；保留原成果，补核对历史记录")
		}
		return nil, err
	}
	var task domain.Task
	p, err := getProject(tx)
	if err != nil {
		return nil, err
	}
	if err := tx.Get("task", c.TaskID, &task); err != nil {
		return nil, err
	}
	before := revision.Before
	if revision.AuthorizationVersion != source.AuthorizationVersion ||
		before.AuthorizationVersion+1 != revision.AuthorizationVersion ||
		before.ID != task.ID || before.ApprovedVersion == 0 || before.CurrentCandidateID != revision.CandidateID ||
		before.CurrentRunID != "" || before.ReservedSeconds != 0 || revision.CandidateID != source.CandidateID ||
		revision.Commit != source.Base || revision.Main != c.Base || revision.PolicyVersion != source.PolicyVersion ||
		revision.ActorID == "" || revision.CreatedAt.IsZero() || revision.CreatedAt.After(source.StartedAt) ||
		before.Generation >= source.Generation || before.Acceptance == revision.Acceptance || revision.Acceptance != task.Acceptance ||
		before.WorkShareID != task.WorkShareID || before.AssignedNodeID != task.AssignedNodeID ||
		(before.DevelopmentNodeID != "" && before.DevelopmentNodeID != source.NodeID) ||
		(task.DevelopmentNodeID != "" && task.DevelopmentNodeID != source.NodeID) ||
		before.GoalVersion != task.GoalVersion || before.GoalAuthorizationVersion != task.GoalAuthorizationVersion ||
		before.BaselineVersion != task.BaselineVersion || before.BaselineDigest != task.BaselineDigest ||
		!sameStrings(before.AllowedPaths, task.AllowedPaths) || !sameStrings(before.RequirementIDs, task.RequirementIDs) ||
		!maps.Equal(before.RequirementRevisions, task.RequirementRevisions) ||
		!receiptMatchesTask(source, task, p) || task.Repairs <= before.Repairs {
		return conflict("验收修订、前后授权版本、原主机或范围与固定工作输入存在冲突；保留原快照")
	}
	var prior domain.Candidate
	if err := tx.Get("candidate", revision.CandidateID, &prior); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return missing("缺少验收修订绑定的原候选；保留原快照")
		}
		return nil, err
	}
	if prior.ID != revision.CandidateID || prior.State != "rejected" || prior.Version < 2 ||
		prior.TaskID != task.ID || prior.SourceRunID != revision.SourceRunID || prior.SourceRunID == source.ID ||
		prior.Head != revision.Head || prior.Commit != revision.Commit || prior.Main != revision.Main ||
		prior.AuthorizationVersion != before.AuthorizationVersion || prior.PolicyVersion != revision.PolicyVersion ||
		prior.BaselineVersion != before.BaselineVersion || prior.BaselineDigest != before.BaselineDigest ||
		prior.CreatedAt.After(revision.CreatedAt) {
		return conflict("原候选与验收修订记录的冻结主干、输入或材料标识不一致")
	}
	if prior.Review == nil || prior.Review.RunID == "" {
		return missing("缺少验收修订前的原审查回执")
	}
	if prior.Review.Candidate != prior.Commit || prior.Review.RunID == source.ID ||
		(prior.Review.Verdict != "changes_requested" && prior.Review.Verdict != "blocked") {
		return conflict("验收修订前的原审查结论与固定输入不一致")
	}
	for _, oid := range []string{c.Base, c.Head, prior.Base, prior.Head, prior.Commit, prior.Main} {
		if _, err := gitops.ParseOID(oid); err != nil {
			return conflict("冻结主干、原候选或本次交付提交标识不完整")
		}
	}
	var production, review domain.Run
	if err := tx.Get("run", prior.SourceRunID, &production); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return missing("缺少验收修订前的原开发执行回执")
		}
		return nil, err
	}
	if err := tx.Get("run", prior.Review.RunID, &review); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return missing("缺少验收修订前的原审查执行回执")
		}
		return nil, err
	}
	if !finishedReviewEvidence(production) || !finishedReviewEvidence(review) {
		return stop("验收修订前的开发或审查尚无成功停止回执")
	}
	if production.ID != prior.SourceRunID || production.Kind != "implement" ||
		production.NodeID != source.NodeID || production.Head != prior.Head || !receiptMatchesTask(production, before, p) ||
		review.ID != prior.Review.RunID || review.Kind != "review" || review.CandidateID != prior.ID ||
		review.Base != prior.Commit || !receiptMatchesTask(review, before, p) ||
		production.Generation >= review.Generation || review.Generation >= source.Generation ||
		production.FinishedAt.After(review.StartedAt) || review.FinishedAt.After(revision.CreatedAt) {
		return conflict("原开发、审查与修订授权的执行代次或主机不一致")
	}
	var archived domain.Review
	var reviewedCandidate string
	if err := tx.Get("review_receipt", review.ID, &archived); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return missing("缺少已归档的原审查回执")
		}
		return nil, err
	}
	if err := tx.Get("review_source_candidate", review.ID, &reviewedCandidate); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return missing("缺少已归档的原审查候选关联")
		}
		return nil, err
	}
	if !reflect.DeepEqual(archived, *prior.Review) || reviewedCandidate != prior.ID {
		return conflict("原审查回执与候选关联存在冲突")
	}
	var ar, recorded domain.Artifact
	if err := tx.Get("candidate_artifact", prior.ID, &ar); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return missing("缺少验收修订前的原候选材料回执")
		}
		return nil, err
	}
	if err := tx.Get("artifact", ar.ID, &recorded); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return missing("缺少验收修订前的原材料记录")
		}
		return nil, err
	}
	if !updateArtifactIdentityValid(ar, production.ID) || !reflect.DeepEqual(recorded, ar) {
		return conflict("原候选材料摘要或归属不一致")
	}
	return []any{revision, prior, production, review, archived, reviewedCandidate, ar, recorded}, nil
}

// A held delivery's input commit is not necessarily the frozen target main.
// Historical receipts keep their original fields, and only an exact prior
// candidate with full source and review provenance may explain a different main.
func deliveryFrozenMain(tx *store.Tx, r domain.Run, o domain.DeliveryOutcomeStatus) (string, bool) {
	base, _, ok := deliveryFrozenMainProof(tx, r, o, 0)
	return base, ok
}

func deliveryFrozenMainProof(tx *store.Tx, r domain.Run, o domain.DeliveryOutcomeStatus, depth int) (string, []any, bool) {
	if depth > 64 {
		return "", nil, false
	}
	base := r.Base
	var proof []any
	if r.DeliveryBase != "" {
		base = r.DeliveryBase
		if len(r.FixedHandoffDigest) != 64 || r.CandidateID != "" || r.Generation < 2 {
			return "", nil, false
		}
		if _, err := hex.DecodeString(r.FixedHandoffDigest); err != nil {
			return "", nil, false
		}
		runs, err := store.List[domain.Run](tx, "run")
		if err != nil {
			return "", nil, false
		}
		var prior *domain.Run
		for i := range runs {
			candidate := &runs[i]
			if candidate.TaskID == r.TaskID && candidate.Generation == r.Generation-1 {
				if prior != nil {
					return "", nil, false
				}
				prior = candidate
			}
		}
		if prior == nil || prior.Kind != "implement" || prior.NodeID != r.NodeID || prior.Head != r.Base ||
			!prior.Quiescent || prior.FinishedAt == nil || (prior.State != "succeeded" && prior.State != "failed" && prior.State != "stopped") ||
			prior.AuthorizationVersion != r.AuthorizationVersion || prior.PolicyVersion != r.PolicyVersion || prior.BaselineVersion != r.BaselineVersion || prior.BaselineDigest != r.BaselineDigest ||
			prior.GoalVersion != r.GoalVersion || prior.GoalAuthorizationVersion != r.GoalAuthorizationVersion || !maps.Equal(prior.RequirementRevisions, r.RequirementRevisions) {
			return "", nil, false
		}
		var history domain.DeliveryOutcomeStatus
		if tx.Get("delivery_outcome_history", prior.ID, &history) != nil || !history.Holding || history.SourceRunID != prior.ID || history.OriginalNodeID != prior.NodeID || history.Base != prior.Base || history.Head != prior.Head {
			return "", nil, false
		}
		proof = append(proof, *prior, history)
		if history.ArtifactState == "accepted" {
			var ar domain.Artifact
			if tx.Get("artifact", history.ArtifactID, &ar) != nil || !updateArtifactIdentityValid(ar, prior.ID) {
				return "", nil, false
			}
			proof = append(proof, ar)
		} else if history.ArtifactState != "not_accepted" || history.ArtifactID != "" || history.Head != prior.Base ||
			!((history.Report != nil && history.Report.ProcessState == "not_started") || (prior.ScopePreservation != nil && prior.ScopePreservation.State == "clean" && prior.ScopePreservation.Base == prior.Base)) {
			return "", nil, false
		}
		inherited, earlier, ok := deliveryFrozenMainProof(tx, *prior, history, depth+1)
		if !ok || inherited != base {
			return "", nil, false
		}
		proof = append(proof, earlier...)
	} else if r.CandidateID != "" {
		var prior domain.Candidate
		if tx.Get("candidate", r.CandidateID, &prior) != nil {
			return "", nil, false
		}
		c := domain.Candidate{ID: "held:" + r.ID, TaskID: r.TaskID, SourceRunID: r.ID, Base: prior.Main, Head: r.Head,
			AuthorizationVersion: r.AuthorizationVersion, PolicyVersion: r.PolicyVersion,
			BaselineVersion: r.BaselineVersion, BaselineDigest: r.BaselineDigest}
		inputProof, ok := ordinaryRepairBaseProof(tx, r, c, true)
		if !ok {
			inputProof, err := revisedRepairBaseProof(tx, r, c, true)
			if err != nil {
				return "", nil, false
			}
			proof = append(proof, inputProof...)
		} else {
			proof = append(proof, inputProof...)
		}
		base = prior.Main
	}
	if _, err := gitops.ParseOID(base); err != nil {
		return "", nil, false
	}
	// Legacy OriginalBase meant the work input (or cumulative delivery base),
	// not necessarily main. Never silently rewrite the archived receipt.
	original := r.Base
	if r.DeliveryBase != "" {
		original = r.DeliveryBase
	}
	if o.OriginalBase != original || (r.DeliveryMain != "" && r.DeliveryMain != base) ||
		(o.FrozenMain != "" && o.FrozenMain != base) {
		return "", nil, false
	}
	return base, proof, true
}

// Use the same proof for both presentation and Owner confirmation. If this is
// an acceptance-revision input, surface the exact failed check instead of the
// generic historical same-authority mismatch. A missing repair candidate has
// no trustworthy main; never fall back to the Run input.
func deliveryFrozenMainFailure(tx *store.Tx, r domain.Run) error {
	if r.CandidateID != "" {
		var prior domain.Candidate
		if err := tx.Get("candidate", r.CandidateID, &prior); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.Fail("source_evidence_missing", "缺少原固定候选来源记录；保留原快照")
			}
			return err
		}
		if prior.AuthorizationVersion != r.AuthorizationVersion {
			c := domain.Candidate{ID: "held:" + r.ID, TaskID: r.TaskID, SourceRunID: r.ID, Base: prior.Main, Head: r.Head,
				AuthorizationVersion: r.AuthorizationVersion, PolicyVersion: r.PolicyVersion,
				BaselineVersion: r.BaselineVersion, BaselineDigest: r.BaselineDigest}
			if _, err := revisedRepairBaseProof(tx, r, c, true); err != nil {
				return err
			}
		}
	}
	return domain.Fail("candidate_changed", "原工作输入、候选来源或冻结主干证据不一致")
}

// An accepted result is prepared from its issued C, not merely any descendant
// of M. Normal same-authority repairs/continuations and explicit handoffs keep
// their existing preparation path. Missing immutable evidence cannot be
// replaced by the latest pointer.
func revisedAcceptancePreparationInput(tx *store.Tx, source domain.Run, c domain.Candidate) (string, bool, error) {
	if source.CandidateID == "" || source.DeliveryBase != "" || source.FixedHandoffDigest != "" {
		return c.Base, false, nil
	}
	var prior domain.Candidate
	priorErr := tx.Get("candidate", source.CandidateID, &prior)
	if priorErr != nil && !errors.Is(priorErr, domain.ErrNotFound) {
		return "", false, priorErr
	}
	if priorErr == nil && prior.AuthorizationVersion == source.AuthorizationVersion {
		return c.Base, false, nil
	}
	var revision taskAcceptanceRevision
	err := tx.Get("task_acceptance_revision", source.TaskID+"_"+strconv.FormatInt(source.AuthorizationVersion, 10), &revision)
	if errors.Is(err, domain.ErrNotFound) {
		err = tx.Get("task_acceptance_input", source.TaskID, &revision)
	}
	if errors.Is(err, domain.ErrNotFound) || err == nil && revision.AuthorizationVersion != source.AuthorizationVersion {
		return c.Base, false, nil
	}
	if err != nil {
		return "", false, err
	}
	if _, err = revisedRepairBaseProof(tx, source, c, false); err != nil {
		return "", true, err
	}
	return source.Base, true, nil
}
