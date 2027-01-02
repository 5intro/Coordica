package app

import (
	"encoding/hex"
	"maps"
	"reflect"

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
		return nil, true
	}
	if proof, ok := ordinaryRepairSourceBaseProof(tx, source, c); ok {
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
			return "", nil, false
		}
		proof = append(proof, inputProof...)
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
