package domain

// PRInspectionFile is a transient Owner-only view, never stored as authority.
type PRInspectionFile struct {
	Head           string `json:"head"`
	Base           string `json:"base"`
	Path           string `json:"path"`
	PreviousPath   string `json:"previous_path,omitempty"`
	Status         string `json:"status"`
	Additions      int    `json:"additions"`
	Deletions      int    `json:"deletions"`
	Changes        int    `json:"changes"`
	DiffURL        string `json:"diff_url"`
	DiffState      string `json:"diff_state"`
	Diff           string `json:"diff,omitempty"`
	DiffRedacted   bool   `json:"diff_redacted"`
	SourceURL      string `json:"source_url,omitempty"`
	SourceState    string `json:"source_state"`
	SourceOID      string `json:"source_oid,omitempty"`
	Source         string `json:"source,omitempty"`
	SourceRedacted bool   `json:"source_redacted"`
}
