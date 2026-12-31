package domain

// TaskRoutingRequest explicitly changes responsibility with a versioned
// Owner decision. Empty review uses the existing independent-review pool;
// empty merge uses the project's existing publication actor.
type TaskRoutingRequest struct {
	ExpectedVersion   int64  `json:"expected_version"`
	DevelopmentNodeID string `json:"development_node_id"`
	ReviewNodeID      string `json:"review_node_id"`
	MergeNodeID       string `json:"merge_node_id"`
	Reason            string `json:"reason"`
}
