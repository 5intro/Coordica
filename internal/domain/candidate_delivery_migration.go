package domain

// A migration changes only one immutable candidate's publication route. The
// existing development authorization is not permission to push or merge.
type CandidateDeliveryMigrationPreviewRequest struct {
	Policy PublicationPolicy `json:"policy"`
}
type CandidateDeliveryMigrationPreview struct {
	CandidateID                 string            `json:"candidate_id"`
	TaskID                      string            `json:"task_id"`
	CandidateVersion            int64             `json:"candidate_version"`
	TaskVersion                 int64             `json:"task_version"`
	ProjectVersion              int64             `json:"project_version"`
	Commit                      string            `json:"commit"`
	Main                        string            `json:"main"`
	SourceRunID                 string            `json:"source_run_id"`
	NodeID                      string            `json:"node_id"`
	Policy                      PublicationPolicy `json:"policy"`
	CanMigrate                  bool              `json:"can_migrate"`
	CanRollback                 bool              `json:"can_rollback"`
	Reason                      string            `json:"reason"`
	Digest                      string            `json:"digest"`
	MigrationVersion            int64             `json:"migration_version"`
	State                       string            `json:"state"`
	RequiresPublicationApproval bool              `json:"requires_publication_approval"`
}
type CandidateDeliveryMigrationRequest struct {
	ExpectedDigest string            `json:"expected_digest"`
	Policy         PublicationPolicy `json:"policy"`
	Reason         string            `json:"reason"`
	Action         string            `json:"action"`
}
type CandidateDeliveryMigrationReceipt struct {
	CandidateID                 string             `json:"candidate_id"`
	TaskID                      string             `json:"task_id"`
	Commit                      string             `json:"commit"`
	Main                        string             `json:"main"`
	SourceRunID                 string             `json:"source_run_id"`
	NodeID                      string             `json:"node_id"`
	MigrationVersion            int64              `json:"migration_version"`
	State                       string             `json:"state"`
	Policy                      PublicationPolicy  `json:"policy"`
	MaterializedDigest          string             `json:"materialized_digest"`
	RequiresPublicationApproval bool               `json:"requires_publication_approval"`
	OriginalPolicy              *PublicationPolicy `json:"original_policy,omitempty"`
}
