// Package prreview defines read-only decisions for an explicitly bound pull
// request. It neither imports remote text as instructions nor grants execution,
// GitHub review, branch push, thread resolution, or merge authority.
package prreview

import (
	"fmt"
	"strconv"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
)

// Target is the immutable review round identity. A head by itself is
// insufficient: a change to the base changes the reviewed comparison.
type Target struct {
	RepositoryID int64
	Number       int
	Head         string
	Base         string
}

func validOID(s string) bool {
	oid, err := gitops.ParseOID(s)
	return err == nil && oid.String() == s
}
func (t Target) Valid() bool {
	return t.RepositoryID > 0 && t.Number > 0 && validOID(t.Head) && validOID(t.Base) &&
		len(t.Head) == len(t.Base) && t.Head != t.Base
}

// Snapshot is acquired by a trusted, permission-checked server adapter. Complete
// means every required evidence page was read successfully and head/base were
// rechecked. On network or permission failure, retain history but set Complete
// false. Identity fields must be verified bindings, not logins or branch names.
type Snapshot struct {
	Target
	Repository       string
	State            string
	Draft            bool
	Complete         bool
	ObservedAt       time.Time
	AuthorAccountID  int64
	DevelopmentNode  string
	AuthorPrincipal  string
	Authorization    int64
	PolicyVersion    int64
	UnresolvedIssues bool // Open/reopened blocking issues from the durable issue index.
}

// Policy describes the local review requirements. It does not replace required
// checks or protected-branch rules. Only a current formal GitHub review can
// satisfy GitHubApprovals; other review sources cannot contribute to that count.
type Policy struct {
	RequireIndependentReview bool
	RequireNode              bool
	RequireHuman             bool // current internal human or formal independent GitHub review
	RequireCloud             bool
	AllowCloud               bool
	ReviewNode               string
	GitHubApprovals          int
	CloudProviders           []domain.ExternalReviewPolicy
	MaxObservationAge        time.Duration
}

type FormalReview struct {
	Target
	ID                  int64
	AccountID           int64
	State               string
	Human               bool
	PermissionVerified  bool
	ObservationVerified bool
}

// LocalReview identifies the actual authorized human or node review receipt.
// Principal is an opaque, verified execution/account identity binding, not a
// password, token, environment variable or self-reported model string.
type LocalReview struct {
	Target
	Authorization   int64
	PolicyVersion   int64
	ReceiptID       string
	FinishedAt      time.Time // trusted completion timestamp for this review receipt
	NodeID          string
	AccountID       int64
	Principal       string
	Kind            string // "node" or "human"
	Verdict         string // "approve", "changes_requested", "blocked"
	ReceiptVerified bool
	InputVerified   bool
	RoleAuthorized  bool
	ReadOnly        bool // required for a node; a human records an internal decision
	Stopped         bool // required for a node
}

// CloudReview wraps the existing enrolled App check / report evidence with a
// separately verified head/base/repository/PR fence. The existing provider
// validator alone cannot prove which base was reviewed.
type CloudReview struct {
	Target
	Report          domain.ExternalReview
	ReceiptVerified bool
}

// ReviewDecision is display/advisory policy state, never authority to merge,
// claim work, approve a task or make a remote write. A caller must still perform
// all existing tests, scope/authorization, publication and GitHub branch gates.
type ReviewDecision struct {
	PolicyMet                 bool
	FormalApprovals           int
	IndependentNode           bool
	InternalHuman             bool
	TrustedCloud              bool
	SelfChecks                int
	UnknownReviewerIdentities int
	NeedFreshReview           bool
	Reasons                   []string
}

func (d *ReviewDecision) reason(code string) {
	for _, have := range d.Reasons {
		if have == code {
			return
		}
	}
	d.Reasons = append(d.Reasons, code)
}
func samePR(a, b Target) bool {
	return a.RepositoryID == b.RepositoryID && a.Number == b.Number
}
func validSnapshot(s Snapshot, now time.Time, maxAge time.Duration) bool {
	// Require a bounded, explicit observation lifetime. No stale display
	// result may be promoted to an actionable latest observation.
	if !s.Target.Valid() || !s.Complete || s.ObservedAt.IsZero() || now.IsZero() ||
		maxAge <= 0 || now.Before(s.ObservedAt) || now.Sub(s.ObservedAt) > maxAge ||
		s.Authorization <= 0 || s.PolicyVersion <= 0 {
		return false
	}
	normalized, err := domain.GitHubRepository("https://github.com/" + s.Repository)
	return err == nil && normalized == s.Repository
}

func Evaluate(s Snapshot, p Policy, formal []FormalReview, local []LocalReview, cloud []CloudReview, now time.Time) ReviewDecision {
	d := ReviewDecision{Reasons: []string{}}
	if p.GitHubApprovals < 0 || !(p.RequireIndependentReview || p.RequireNode || p.RequireHuman || p.RequireCloud || p.GitHubApprovals > 0) ||
		p.RequireCloud && !p.AllowCloud || p.AllowCloud && (len(p.CloudProviders) == 0 || domain.ValidateExternalReviewPolicy(p.CloudProviders) != nil) {
		d.reason("review_policy_invalid")
		return d
	}
	if !validSnapshot(s, now, p.MaxObservationAge) {
		d.reason("current_observation_unavailable")
		d.NeedFreshReview = true
		return d
	}
	if s.State != "open" {
		d.reason("pr_not_open")
		return d
	}
	if s.Draft {
		d.reason("draft_tracking_only")
	}
	if s.AuthorAccountID <= 0 {
		d.reason("author_identity_unknown")
	}
	// Formal GitHub evidence is reduced independently from local review or
	// cloud sources. Comments do not supersede formal reviews; dismissed
	// approvals and stale approvals never count. A changes request remains
	// a blocker across head/base changes until a later verified formal action.
	latest, conflict := effectiveFormalReviews(formal, s)
	if conflict {
		d.reason("formal_review_evidence_conflict")
	}
	for _, r := range latest {
		if r.PermissionVerified && r.State == "CHANGES_REQUESTED" {
			d.reason("formal_changes_requested")
		}
		if r.PermissionVerified && r.State == "APPROVED" && r.Target == s.Target {
			d.FormalApprovals++
		}
	}

	// Review receipts are immutable. Reject conflicting duplicate receipt IDs
	// instead of letting iteration order produce a green result.
	byReceipt := map[string]LocalReview{}
	for _, r := range local {
		if r.Target != s.Target || r.Authorization != s.Authorization || r.PolicyVersion != s.PolicyVersion ||
			r.ReceiptID == "" || r.FinishedAt.IsZero() || now.Before(r.FinishedAt) || !r.ReceiptVerified {
			continue
		}
		if prior, ok := byReceipt[r.ReceiptID]; ok && prior != r {
			d.reason("local_review_evidence_conflict")
			continue
		}
		byReceipt[r.ReceiptID] = r
	}
	// A later verified review of the same round may supersede a prior
	// verdict by the same reviewer; unresolved issues are independently
	// checked below instead of disappearing just because a receipt changed.
	type localReviewer struct {
		kind, node, principal string
		account               int64
	}
	latestLocal := map[localReviewer]LocalReview{}
	for _, r := range byReceipt {
		key := localReviewer{r.Kind, r.NodeID, r.Principal, r.AccountID}
		if prior, ok := latestLocal[key]; ok {
			if r.FinishedAt.Equal(prior.FinishedAt) && prior != r {
				d.reason("local_review_evidence_conflict")
			}
			if !r.FinishedAt.After(prior.FinishedAt) {
				continue
			}
		}
		latestLocal[key] = r
	}
	for _, r := range latestLocal {
		if !r.InputVerified || !r.RoleAuthorized || r.Kind == "node" && (!r.ReadOnly || !r.Stopped || r.NodeID == "") ||
			(r.Kind != "node" && r.Kind != "human") {
			continue
		}
		// Same node or account/principal never qualifies as independent.
		// Missing identity is not proof of different identity either.
		independent := s.AuthorAccountID > 0 && r.AccountID > 0 && r.AccountID != s.AuthorAccountID &&
			s.AuthorPrincipal != "" && r.Principal != "" && r.Principal != s.AuthorPrincipal
		if r.Kind == "node" {
			independent = independent && s.DevelopmentNode != "" && r.NodeID != s.DevelopmentNode
			if p.ReviewNode != "" && r.NodeID != p.ReviewNode {
				continue
			}
		}
		if !independent {
			if s.AuthorAccountID == 0 || r.AccountID <= 0 || s.AuthorPrincipal == "" || r.Principal == "" ||
				r.Kind == "node" && s.DevelopmentNode == "" {
				d.UnknownReviewerIdentities++
			} else {
				d.SelfChecks++
			}
			continue
		}
		switch r.Verdict {
		case "changes_requested", "blocked":
			d.reason("local_review_blocked")
		case "approve":
			if r.Kind == "node" {
				d.IndependentNode = true
			} else {
				d.InternalHuman = true
			}
		}
	}

	if p.AllowCloud {
		reports := []domain.ExternalReview{}
		accepted := map[string]domain.ExternalReview{}
		for _, item := range cloud {
			if item.Target != s.Target || !item.ReceiptVerified ||
				!reportLinkMatches(s, item.Report) {
				continue
			}
			// Reuse the existing enrolled actor/App/check/structured report
			// gate. A bot comment without its matching Check Run is not proof.
			for _, enrolled := range p.CloudProviders {
				if domain.ExternalReviewVerdict(enrolled, item.Report, s.Head, "success") {
					key := item.Report.Provider + "/" + item.Report.Kind
					if prior, ok := accepted[key]; ok && prior != item.Report {
						d.reason("cloud_review_evidence_conflict")
					}
					accepted[key] = item.Report
				}
				if domain.ExternalReviewVerdict(enrolled, item.Report, s.Head, "failure") {
					d.reason("trusted_cloud_changes_requested")
				}
			}
		}
		for _, report := range accepted {
			reports = append(reports, report)
		}
		d.TrustedCloud = domain.ExternalReviewsReady(p.CloudProviders, reports, s.Head)
	}
	if s.UnresolvedIssues {
		d.reason("blocking_issues_unresolved")
	}
	if p.RequireNode && !d.IndependentNode {
		d.reason("independent_node_review_required")
	}
	if p.RequireHuman && !d.InternalHuman && d.FormalApprovals == 0 {
		d.reason("human_review_required")
	}
	if p.RequireCloud && !d.TrustedCloud {
		d.reason("trusted_cloud_review_required")
	}
	if p.RequireIndependentReview && !(d.IndependentNode || d.InternalHuman || d.TrustedCloud || d.FormalApprovals > 0) {
		d.reason("independent_review_required")
	}
	if d.FormalApprovals < p.GitHubApprovals {
		d.reason("formal_github_approval_required")
	}
	d.NeedFreshReview = !(d.IndependentNode || d.InternalHuman || d.TrustedCloud || d.FormalApprovals > 0)
	d.PolicyMet = len(d.Reasons) == 0
	return d
}

func effectiveFormalReviews(rows []FormalReview, s Snapshot) (map[int64]FormalReview, bool) {
	seen := map[int64]FormalReview{}
	latest := map[int64]FormalReview{}
	conflict := false
	for _, r := range rows {
		if !r.Target.Valid() || !samePR(r.Target, s.Target) || r.ID <= 0 ||
			r.AccountID <= 0 || !r.ObservationVerified ||
			r.AccountID == s.AuthorAccountID || s.AuthorAccountID <= 0 {
			continue
		}
		if prior, ok := seen[r.ID]; ok && prior != r {
			conflict = true
			continue
		}
		seen[r.ID] = r
		if !r.Human {
			continue
		}
		if r.State != "APPROVED" && r.State != "CHANGES_REQUESTED" && r.State != "DISMISSED" {
			continue // COMMENTED, PENDING, reactions or unknown states do not approve.
		}
		prior, ok := latest[r.AccountID]
		if !ok || r.ID > prior.ID {
			latest[r.AccountID] = r
		}
	}
	return latest, conflict
}

func reportLinkMatches(s Snapshot, r domain.ExternalReview) bool {
	// GitHub adapter uses an exact canonical issue-comment link. Do not
	// accept caller-supplied lookalike sites or a link to any other PR.
	return r.ReportID > 0 && r.URL == fmt.Sprintf("https://github.com/%s/pull/%d#issuecomment-%s",
		s.Repository, s.Number, strconv.FormatInt(r.ReportID, 10))
}
