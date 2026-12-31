package domain

// A share authorizes only an immutable accepted version, for one paired node
// identity. It never authorizes the original requirement or another version.
type DocumentShare struct {
	ID              string `json:"id"`
	ProjectID       string `json:"project_id"`
	DocumentID      string `json:"document_id"`
	DocumentVersion int64  `json:"document_version"`
	Digest          string `json:"digest"`
	NodeID          string `json:"node_id"`
	Version         int64  `json:"version"`
	Revoked         bool   `json:"revoked"`
}

type DocumentShareRequest struct {
	ProjectID       string `json:"project_id"`
	DocumentID      string `json:"document_id"`
	DocumentVersion int64  `json:"document_version"`
	Digest          string `json:"digest"`
	NodeID          string `json:"node_id"`
	ExpectedVersion int64  `json:"expected_version"`
	Action          string `json:"action"`
}

type SharedRunnerDocument struct {
	ID      string `json:"id"`
	NodeID  string `json:"node_id"`
	Version int64  `json:"version"`
	Digest  string `json:"digest"`
	Title   string `json:"title"`
	Body    string `json:"body"`
}
