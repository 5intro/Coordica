package domain

// PRExternalReviewPreviewRequest identifies an already observed ordinary PR
// and the explicitly selected reviewer. It cannot mint a task or Run, grant
// scope, start an agent, or publish a review.
type PRExternalReviewPreviewRequest struct {
	ExpectedCardVersion      int64  `json:"expected_card_version"`
	ExpectedRepositoryID     int64  `json:"expected_repository_id"`
	ExpectedHeadRepositoryID int64  `json:"expected_head_repository_id"`
	Head                     string `json:"head"`
	Base                     string `json:"base"`
	ReviewNodeID             string `json:"review_node_id"`
	Tool                     string `json:"tool"`
	IncludeDraft             bool   `json:"include_draft"`
}

// PRExternalReviewMaterialPlan contains no source bytes or fetch instruction.
// The enumerated paths are only a prospective intersection of the observed
// change list and currently approved scope. It is not a grant or a manifest.
type PRExternalReviewMaterialPlan struct {
	RepositoryID          int64    `json:"repository_id"`
	HeadRepositoryID      int64    `json:"head_repository_id"`
	Number                int      `json:"number"`
	Head                  string   `json:"head"`
	Base                  string   `json:"base"`
	TargetBranch          string   `json:"target_branch"`
	AllowedFileCandidates []string `json:"allowed_file_candidates"`
	ExcludedFileCount     int      `json:"excluded_file_count"`
	RequiredProofs        []string `json:"required_proofs"`
}

type PRExternalReviewPreview struct {
	CardID                      string                       `json:"card_id"`
	CardVersion                 int64                        `json:"card_version"`
	ProjectID                   string                       `json:"project_id"`
	ProjectPolicyVersion        int64                        `json:"project_policy_version"`
	BaselineVersion             int64                        `json:"baseline_version"`
	BaselineDigest              string                       `json:"baseline_digest,omitempty"`
	GoalVersion                 int64                        `json:"goal_version,omitempty"`
	GoalAuthorizationVersion    int64                        `json:"goal_authorization_version,omitempty"`
	DevelopmentNodeID           string                       `json:"development_node_id,omitempty"`
	ReviewNodeID                string                       `json:"review_node_id"`
	ReviewNodeVersion           int64                        `json:"review_node_version,omitempty"`
	Tool                        string                       `json:"tool"`
	CurrentObservation          bool                         `json:"current_observation"`
	ReviewRoleObserved          bool                         `json:"review_role_observed"`
	IndependentIdentityVerified bool                         `json:"independent_identity_verified"`
	MaterialVerified            bool                         `json:"material_verified"`
	Executable                  bool                         `json:"executable"`
	Mode                        string                       `json:"mode"`
	Reasons                     []string                     `json:"reasons"`
	Material                    PRExternalReviewMaterialPlan `json:"material"`
}
