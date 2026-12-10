package app

import (
	"encoding/json"
	"errors"

	"coordica/internal/domain"
	"coordica/internal/store"
)

var errDocsRequirementSource = domain.Fail("docs_source_unavailable", "无法核对所选文档需求原件")

type docsSourceManifest struct {
	SHA256  string `json:"sha256"`
	Bytes   int    `json:"bytes"`
	Records int    `json:"records"`
}

type docsRequirementEnvelope struct {
	Version      int                `json:"version"`
	ProjectID    string             `json:"project_id"`
	Use          string             `json:"use"`
	ProposalOnly bool               `json:"proposal_only"`
	Manifest     docsSourceManifest `json:"manifest"`
	Requirement  json.RawMessage    `json:"requirement"`
}

// serializeDocsRequirement is the offline serialization boundary for one
// preselected requirement. It has no caller credential, transport or write path.
// A source binding verifies provenance; a future runtime caller must separately
// establish authority to supply that source.
func serializeDocsRequirement(tx *store.Tx, projectID string, selected domain.InitializationRequirementSource) ([]byte, error) {
	project, err := getProject(tx)
	if err != nil {
		return nil, err
	}
	epoch, err := store.CoordinationEpoch(tx)
	if err != nil {
		return nil, err
	}
	if project.ID != projectID || selected.ScopeDigest != initializationSourceScope(project.ID, epoch) ||
		selected.ID == "" || selected.ContentRevision < 1 {
		return nil, errDocsRequirementSource
	}

	var current domain.Requirement
	if err = tx.Get("requirement", selected.ID, &current); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, errDocsRequirementSource
		}
		return nil, err
	}
	if current.ID != selected.ID || domain.RequirementRevisionNumber(current) < selected.ContentRevision {
		return nil, errDocsRequirementSource
	}
	use := "historical_reference"
	read := savedInitializationRequirement
	if domain.RequirementActive(current) && domain.RequirementRevisionNumber(current) == selected.ContentRevision {
		use = "current_reference"
		read = activeInitializationRequirement
	}
	source, err := read(tx, selected.ID, selected.ContentRevision)
	if errors.Is(err, errInitializationRequirement) {
		return nil, errDocsRequirementSource
	}
	if err != nil {
		return nil, err
	}
	material, err := json.Marshal(source)
	if err != nil {
		return nil, err
	}
	digest := Hash(string(material))
	if digest != selected.ContentDigest {
		return nil, errDocsRequirementSource
	}

	return json.Marshal(docsRequirementEnvelope{
		Version: 1, ProjectID: project.ID, Use: use, ProposalOnly: true,
		Manifest:    docsSourceManifest{SHA256: digest, Bytes: len(material), Records: 1},
		Requirement: material,
	})
}
