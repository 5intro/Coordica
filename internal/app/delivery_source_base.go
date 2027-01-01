package app

import (
	"encoding/hex"
	"maps"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

// Base is the issued input of this Run. A verified P118 continuation uses
// the stopped original node's saved Head as that input; DeliveryBase records
// the original cumulative scope. Only accept this difference if the exact
// previous stopped Run and its archived accepted material receipt exist.
func candidateSourceBaseMatches(tx *store.Tx, source domain.Run, c domain.Candidate) bool {
	if source.Base == c.Base {
		return true
	}
	if source.Kind != "implement" || source.TaskID != c.TaskID || source.Head != c.Head ||
		source.DeliveryOutcomeVersion != domain.DeliveryOutcomeContractVersion ||
		source.DeliveryOutcome == nil || source.DeliveryOutcome.Outcome != "delivered" ||
		source.DeliveryBase != c.Base || source.DeliveryBase == "" || source.Generation < 2 ||
		len(source.FixedHandoffDigest) != 64 {
		return false
	}
	if _, err := hex.DecodeString(source.FixedHandoffDigest); err != nil {
		return false
	}
	for _, oid := range []string{source.Base, source.Head, source.DeliveryBase} {
		if _, err := gitops.ParseOID(oid); err != nil {
			return false
		}
	}
	runs, err := store.List[domain.Run](tx, "run")
	if err != nil {
		return false
	}
	var prior *domain.Run
	for i := range runs {
		r := &runs[i]
		if r.TaskID == source.TaskID && r.Generation == source.Generation-1 {
			if prior != nil {
				return false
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
		return false
	}
	var history domain.DeliveryOutcomeStatus
	if err = tx.Get("delivery_outcome_history", prior.ID, &history); err != nil {
		return false
	}
	if !history.Holding || history.SourceRunID != prior.ID || history.OriginalNodeID != source.NodeID ||
		history.Head != source.Base || history.Base != prior.Base || history.OriginalBase != source.DeliveryBase ||
		history.ArtifactState != "accepted" || history.ArtifactID == "" {
		return false
	}
	var artifact domain.Artifact
	if err = tx.Get("artifact", history.ArtifactID, &artifact); err != nil {
		return false
	}
	if artifact.ID != history.ArtifactID || artifact.RunID != prior.ID || artifact.Size <= 0 || artifact.Size > gitops.MaxBundleBytes || len(artifact.SHA256) != 64 || artifact.ID != prior.ID+"_"+artifact.SHA256 {
		return false
	}
	if _, err = hex.DecodeString(artifact.SHA256); err != nil {
		return false
	}
	return true
}
