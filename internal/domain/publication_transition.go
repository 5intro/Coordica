package domain

// A preview is observed information, not approval, a lease, or remote
// publication authority. Its digest binds the complete visible effects.
type PublicationTransitionRequest struct {
	ExpectedVersion int64             `json:"expected_version"`
	Policy          PublicationPolicy `json:"policy"`
}

type PublicationTransitionConfirmation struct {
	ExpectedVersion int64             `json:"expected_version"`
	Policy          PublicationPolicy `json:"policy"`
	PreviewDigest   string            `json:"preview_digest"`
	Reason          string            `json:"reason"`
}
type PublicationTransitionBlocker struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Reason string `json:"reason"`
}
type PublicationTaskImpact struct {
	TaskID             string   `json:"task_id"`
	TaskVersion        int64    `json:"task_version"`
	TaskTitle          string   `json:"task_title"`
	State              string   `json:"state"`
	DevelopmentNodeID  string   `json:"development_node_id"`
	ReviewNodeID       string   `json:"review_node_id"`
	MergeNodeID        string   `json:"merge_node_id"`
	CurrentPublisher   string   `json:"current_publisher"`
	RequestedPublisher string   `json:"requested_publisher"`
	Issues             []string `json:"issues"`
}
type PublicationCandidateImpact struct {
	CandidateID        string   `json:"candidate_id"`
	CandidateVersion   int64    `json:"candidate_version"`
	TaskID             string   `json:"task_id"`
	State              string   `json:"state"`
	Commit             string   `json:"commit"`
	ApprovedCommit     string   `json:"approved_commit"`
	CurrentPublisher   string   `json:"current_publisher"`
	RequestedPublisher string   `json:"requested_publisher"`
	Issues             []string `json:"issues"`
}
type PublicationNodeImpact struct {
	NodeID            string   `json:"node_id"`
	NodeName          string   `json:"node_name"`
	LocalCenter       bool     `json:"local_center"`
	CurrentlyEligible bool     `json:"currently_eligible"`
	RequestedEligible bool     `json:"requested_eligible"`
	Issues            []string `json:"issues"`
}
type PublicationTransitionPreview struct {
	ProjectVersion         int64                          `json:"project_version"`
	CurrentPolicy          PublicationPolicy              `json:"current_policy"`
	RequestedPolicy        PublicationPolicy              `json:"requested_policy"`
	Digest                 string                         `json:"digest"`
	Allowed                bool                           `json:"allowed"`
	Blockers               []PublicationTransitionBlocker `json:"blockers"`
	Tasks                  []PublicationTaskImpact        `json:"tasks"`
	Candidates             []PublicationCandidateImpact   `json:"candidates"`
	Nodes                  []PublicationNodeImpact        `json:"nodes"`
	CenterAdapterAvailable bool                           `json:"center_adapter_available"`
}

// Candidate publication may differ from the project setting due to a frozen
// candidate or an explicit original-node handoff. This read-only projection
// cannot substitute for the independent exact candidate migration grant.
type PublicationApprovalPreview struct {
	ProjectVersion              int64             `json:"project_version"`
	TaskID                      string            `json:"task_id"`
	TaskVersion                 int64             `json:"task_version"`
	CandidateID                 string            `json:"candidate_id,omitempty"`
	CandidateVersion            int64             `json:"candidate_version,omitempty"`
	CandidateCommit             string            `json:"candidate_commit,omitempty"`
	CurrentPolicy               PublicationPolicy `json:"current_policy"`
	EffectivePolicy             PublicationPolicy `json:"effective_policy"`
	Publisher                   string            `json:"publisher"`
	SourceNodeID                string            `json:"source_node_id,omitempty"`
	DevelopmentNodeID           string            `json:"development_node_id"`
	ReviewNodeID                string            `json:"review_node_id"`
	MergeNodeID                 string            `json:"merge_node_id"`
	Issues                      []string          `json:"issues"`
	CenterAdapterAvailable      bool              `json:"center_adapter_available"`
	PublicationBlocked          bool              `json:"publication_blocked"`
	RequiresPublicationApproval bool              `json:"requires_publication_approval"`
}
