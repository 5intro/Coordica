package domain

// PRMaterialRequest explicitly limits preparation to the entire observed changed
// file set. This is an Owner-only observation request, not an execution grant.
type PRMaterialRequest struct {
	ExpectedVersion int64    `json:"expected_version"`
	Head            string   `json:"head"`
	Base            string   `json:"base"`
	Paths           []string `json:"paths"`
}

type PRMaterialEntry struct {
	Path         string `json:"path"`
	Status       string `json:"status"`
	SourceOID    string `json:"source_oid,omitempty"`
	SourceSHA256 string `json:"source_sha256,omitempty"`
	SourceBytes  int    `json:"source_bytes,omitempty"`
	DiffSHA256   string `json:"diff_sha256,omitempty"`
	DiffBytes    int    `json:"diff_bytes,omitempty"`
	Failure      string `json:"failure,omitempty"`
}

// PRMaterialManifest contains no raw file contents or instructions. Even a
// complete manifest is not a checkout, review result, Run or approval.
type PRMaterialManifest struct {
	ID             string            `json:"id"`
	PreparedBy     string            `json:"prepared_by"`
	ProjectID      string            `json:"project_id"`
	RepositoryID   int64             `json:"repository_id"`
	PRNumber       int               `json:"pr_number"`
	CardID         string            `json:"card_id"`
	CardVersion    int64             `json:"card_version"`
	ProjectVersion int64             `json:"project_version"`
	PolicyVersion  int64             `json:"policy_version"`
	ConfigVersion  int64             `json:"config_version"`
	Head           string            `json:"head"`
	Base           string            `json:"base"`
	Entries        []PRMaterialEntry `json:"entries"`
	Complete       bool              `json:"complete"`
}
