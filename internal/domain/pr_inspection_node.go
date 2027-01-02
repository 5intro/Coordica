package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"time"
)

// Optional presence response header only; legacy heartbeat/claim unchanged.
const PRInspectionNodeHeader = "X-Coordica-PR-Inspection"

// Separate feature negotiation keeps old strict receipt decoders compatible.
const PRInspectionViewerHeader = "X-Coordica-PR-Viewer"

var prInspectionSHA = regexp.MustCompile(`^[a-f0-9]{40}$`)

type PRInspectionNodeGrant struct {
	ID                       string `json:"id"`
	ProjectID                string `json:"project_id"`
	ProjectPolicyVersion     int64  `json:"project_policy_version"`
	ConfigVersion            int64  `json:"config_version"`
	CardID                   string `json:"card_id"`
	CardVersion              int64  `json:"card_version"`
	NodeID                   string `json:"node_id"`
	TaskID                   string `json:"task_id,omitempty"`
	TaskAuthorizationVersion int64  `json:"task_authorization_version,omitempty"`
	Repository               string `json:"repository"`
	RepositoryID             int64  `json:"repository_id"`
	Number                   int    `json:"number"`
	Head                     string `json:"head"`
	Base                     string `json:"base"`
	Attempt                  int64  `json:"attempt"`
}

func (g PRInspectionNodeGrant) Key() string {
	g.ID = ""
	b, _ := json.Marshal(g)
	h := sha256.Sum256(b)
	return "prpatrol_" + hex.EncodeToString(h[:])
}
func (g PRInspectionNodeGrant) Valid() bool {
	repo, e := GitHubRepository("https://github.com/" + g.Repository)
	return e == nil && repo == g.Repository && g.ID == g.Key() && ChatIdentifier.MatchString(g.ProjectID) && ChatIdentifier.MatchString(g.CardID) && ChatIdentifier.MatchString(g.NodeID) &&
		(g.TaskID == "" && g.TaskAuthorizationVersion == 0 || ChatIdentifier.MatchString(g.TaskID) && g.TaskAuthorizationVersion >= 0) && g.ProjectPolicyVersion >= 0 && g.ConfigVersion > 0 && g.CardVersion > 0 && g.RepositoryID > 0 && g.Number > 0 && prInspectionSHA.MatchString(g.Head) && prInspectionSHA.MatchString(g.Base) && g.Attempt > 0
}

type PRInspectionNodeReview struct {
	ID       int64  `json:"id"`
	AuthorID int64  `json:"author_id"`
	State    string `json:"state"`
	Commit   string `json:"commit,omitempty"`
}
type PRInspectionNodeComment struct {
	ID       int64  `json:"id"`
	ThreadID int64  `json:"thread_id"`
	AuthorID int64  `json:"author_id"`
	Kind     string `json:"kind"`
}
type PRInspectionNodeCheck struct {
	ID    int64  `json:"id"`
	AppID int64  `json:"app_id"`
	State string `json:"state"`
}

// Advisory only: bounded stable identifiers, finite states, no raw body/path,
// credentials, URLs, output, authority or commands.
type PRInspectionNodeObservation struct {
	// Authenticated node-reported local viewer; advisory, never approval proof.
	ViewerAccountID int64                     `json:"viewer_account_id,omitempty"`
	Reviews         []PRInspectionNodeReview  `json:"reviews"`
	Comments        []PRInspectionNodeComment `json:"comments"`
	Checks          []PRInspectionNodeCheck   `json:"checks"`
	LegacyStatuses  int                       `json:"legacy_statuses"`
	ChangedFiles    int                       `json:"changed_files"`
}

func ValidPRInspectionNodeFailure(v string) bool {
	switch v {
	case "adapter_unconfigured", "credentials_invalid", "access_denied_or_rate_limited", "rate_limited", "repository_or_pr_unavailable", "repository_not_configured", "repository_identity_mismatch", "invalid_pr_identity", "invalid_review_identity", "invalid_review_state", "invalid_comment_identity", "invalid_file_identity", "invalid_page", "pagination_incomplete", "pagination_changed", "interrupted", "network_or_response_failure", "pr_changed_during_read", "invalid_observation", "snapshot_changed":
		return true
	}
	return false
}

type PRInspectionNodeReceipt struct {
	Grant       PRInspectionNodeGrant        `json:"grant"`
	FailureCode string                       `json:"failure_code,omitempty"`
	Observation *PRInspectionNodeObservation `json:"observation,omitempty"`
}

func (r PRInspectionNodeReceipt) Valid() bool {
	if !r.Grant.Valid() {
		return false
	}
	if r.FailureCode != "" {
		return r.Observation == nil && ValidPRInspectionNodeFailure(r.FailureCode)
	}
	o := r.Observation
	if o == nil || o.ViewerAccountID < 0 || len(o.Reviews) > 500 || len(o.Comments) > 1000 || len(o.Checks) > 1000 || o.LegacyStatuses < 0 || o.LegacyStatuses > 1000 || o.ChangedFiles < 0 || o.ChangedFiles > 500 {
		return false
	}
	reviews := map[int64]bool{}
	for _, v := range o.Reviews {
		if v.ID <= 0 || reviews[v.ID] || v.AuthorID <= 0 || v.Commit != "" && !prInspectionSHA.MatchString(v.Commit) {
			return false
		}
		switch v.State {
		case "PENDING", "COMMENTED", "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
		default:
			return false
		}
		reviews[v.ID] = true
	}
	comments := map[string]map[int64]bool{"inline": {}, "issue": {}}
	for _, v := range o.Comments {
		seen := comments[v.Kind]
		if seen == nil || seen[v.ID] || v.ID <= 0 || v.ThreadID <= 0 || v.AuthorID <= 0 {
			return false
		}
		seen[v.ID] = true
	}
	checks := map[int64]bool{}
	for _, v := range o.Checks {
		if v.ID <= 0 || checks[v.ID] || v.AppID <= 0 || v.State != "success" && v.State != "failure" && v.State != "pending" {
			return false
		}
		checks[v.ID] = true
	}
	return true
}

type PRInspectionNodeAck struct {
	ID       string `json:"id"`
	Recorded bool   `json:"recorded"`
}

// PRViewerRelation compares numeric observations only; different IDs cannot
// establish independent people or proven execution identities. Zero is unknown.
func PRViewerRelation(a, b int64) string {
	if a <= 0 || b <= 0 {
		return "unknown"
	}
	if a == b {
		return "same_account"
	}
	return "different_observed_accounts"
}

type PRInspectionNodeCardStatus struct {
	ID              string                       `json:"id"`
	NodeID          string                       `json:"node_id"`
	Summary         PRInspectionSummary          `json:"summary"`
	TaskID          string                       `json:"task_id,omitempty"`
	LastAttempt     *time.Time                   `json:"last_attempt,omitempty"`
	LastSuccess     *time.Time                   `json:"last_success,omitempty"`
	NextCheck       *time.Time                   `json:"next_check,omitempty"`
	FailureCode     string                       `json:"failure_code,omitempty"`
	Attempts        int64                        `json:"attempts"`
	ObservationHead string                       `json:"observation_head,omitempty"`
	ObservationBase string                       `json:"observation_base,omitempty"`
	ViewerCurrent   bool                         `json:"viewer_current,omitempty"`
	Observation     *PRInspectionNodeObservation `json:"observation,omitempty"`
}
type PRInspectionNodeStatus struct {
	NodeID        string                       `json:"node_id"`
	ProjectID     string                       `json:"project_id"`
	Enabled       bool                         `json:"enabled"`
	ProjectPaused bool                         `json:"project_paused"`
	Cards         []PRInspectionNodeCardStatus `json:"cards"`
}
