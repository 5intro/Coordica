package prreview

import (
	"slices"
	"strings"
	"testing"
	"time"

	"coordica/internal/domain"
)

var now = time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)

func oid(c string) string { return strings.Repeat(c, 40) }
func snapshot() Snapshot {
	return Snapshot{
		Target:     Target{RepositoryID: 1, Number: 19, Head: oid("a"), Base: oid("b")},
		Repository: "example/synthetic", State: "open", Complete: true, ObservedAt: now,
		AuthorAccountID: 10, DevelopmentNode: "host-a", AuthorPrincipal: "principal-a",
		Authorization: 3, PolicyVersion: 12,
	}
}
func reviewPolicy() Policy {
	return Policy{RequireIndependentReview: true, RequireNode: true, GitHubApprovals: 1, MaxObservationAge: time.Minute}
}
func formal(s Snapshot, state string, id, actor int64) FormalReview {
	return FormalReview{Target: s.Target, ID: id, AccountID: actor, State: state,
		Human: true, PermissionVerified: true, ObservationVerified: true}
}
func nodeReview(s Snapshot) LocalReview {
	return LocalReview{Target: s.Target, Authorization: s.Authorization, PolicyVersion: s.PolicyVersion,
		ReceiptID: "run-review-1", FinishedAt: now, NodeID: "host-b", AccountID: 20, Principal: "principal-b",
		Kind: "node", Verdict: "approve", ReceiptVerified: true, InputVerified: true,
		RoleAuthorized: true, ReadOnly: true, Stopped: true}
}

func TestReviewSourcesAreDistinctAndFenceBothCommits(t *testing.T) {
	s, p := snapshot(), reviewPolicy()
	n, f := nodeReview(s), formal(s, "APPROVED", 1, 20)
	d := Evaluate(s, p, []FormalReview{f}, []LocalReview{n}, nil, now)
	if !d.PolicyMet || !d.IndependentNode || d.FormalApprovals != 1 || d.TrustedCloud || d.InternalHuman {
		t.Fatalf("current independent review plus formal approval must satisfy this policy: %+v", d)
	}

	for _, tc := range []struct {
		name   string
		change func(*Snapshot, *LocalReview, *FormalReview)
		want   string
	}{
		{"different head", func(s *Snapshot, _ *LocalReview, _ *FormalReview) { s.Head = oid("c") }, "independent_node_review_required"},
		{"same head changed base", func(s *Snapshot, _ *LocalReview, _ *FormalReview) { s.Base = oid("c") }, "formal_github_approval_required"},
		{"wrong stable repository", func(_ *Snapshot, n *LocalReview, _ *FormalReview) { n.RepositoryID = 99 }, "independent_node_review_required"},
		{"wrong PR", func(_ *Snapshot, n *LocalReview, _ *FormalReview) { n.Number++ }, "independent_node_review_required"},
		{"changed task authority", func(s *Snapshot, _ *LocalReview, _ *FormalReview) { s.Authorization++ }, "independent_node_review_required"},
		{"changed policy", func(s *Snapshot, _ *LocalReview, _ *FormalReview) { s.PolicyVersion++ }, "independent_node_review_required"},
		{"comment not approval", func(_ *Snapshot, _ *LocalReview, f *FormalReview) { f.State = "COMMENTED" }, "formal_github_approval_required"},
		{"bot not formal", func(_ *Snapshot, _ *LocalReview, f *FormalReview) { f.Human = false }, "formal_github_approval_required"},
		{"draft not landable", func(s *Snapshot, _ *LocalReview, _ *FormalReview) { s.Draft = true }, "draft_tracking_only"},
		{"incomplete read", func(s *Snapshot, _ *LocalReview, _ *FormalReview) { s.Complete = false }, "current_observation_unavailable"},
		{"stale observation", func(s *Snapshot, _ *LocalReview, _ *FormalReview) { s.ObservedAt = now.Add(-2 * time.Minute) }, "current_observation_unavailable"},
		{"unknown author identity", func(s *Snapshot, _ *LocalReview, _ *FormalReview) { s.AuthorAccountID = 0 }, "author_identity_unknown"},
		{"unconfirmed reviewer stop", func(_ *Snapshot, n *LocalReview, _ *FormalReview) { n.Stopped = false }, "independent_node_review_required"},
		{"not read-only", func(_ *Snapshot, n *LocalReview, _ *FormalReview) { n.ReadOnly = false }, "independent_node_review_required"},
		{"revoked role", func(_ *Snapshot, n *LocalReview, _ *FormalReview) { n.RoleAuthorized = false }, "independent_node_review_required"},
		{"unverified review material", func(_ *Snapshot, n *LocalReview, _ *FormalReview) { n.InputVerified = false }, "independent_node_review_required"},
		{"blocking issue retained", func(s *Snapshot, _ *LocalReview, _ *FormalReview) { s.UnresolvedIssues = true }, "blocking_issues_unresolved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := snapshot()
			n, f := nodeReview(s), formal(s, "APPROVED", 1, 20)
			tc.change(&s, &n, &f)
			d := Evaluate(s, p, []FormalReview{f}, []LocalReview{n}, nil, now)
			if d.PolicyMet || !slices.Contains(d.Reasons, tc.want) {
				t.Fatalf("expected %s: %+v", tc.want, d)
			}
		})
	}
}

func TestFormalGitHubApprovalCountsDistinctCurrentHumanActors(t *testing.T) {
	s, p := snapshot(), reviewPolicy()
	n := nodeReview(s)
	a := formal(s, "APPROVED", 1, 20)
	comment := formal(s, "COMMENTED", 2, 20)
	d := Evaluate(s, p, []FormalReview{a, comment, a}, []LocalReview{n}, nil, now)
	if !d.PolicyMet || d.FormalApprovals != 1 {
		t.Fatalf("a duplicate and comment cannot inflate or dismiss approval: %+v", d)
	}
	p.GitHubApprovals = 2
	d = Evaluate(s, p, []FormalReview{a, formal(s, "APPROVED", 3, 20), formal(s, "APPROVED", 4, 10)}, []LocalReview{n}, nil, now)
	if d.PolicyMet || d.FormalApprovals != 1 {
		t.Fatalf("same actor and author self-review cannot add independent approval: %+v", d)
	}
	p.GitHubApprovals = 1
	for _, state := range []string{"CHANGES_REQUESTED", "DISMISSED"} {
		d = Evaluate(s, p, []FormalReview{formal(s, state, 3, 20), a, comment}, []LocalReview{n}, nil, now)
		if d.PolicyMet || d.FormalApprovals != 0 {
			t.Fatalf("old approval survived %s: %+v", state, d)
		}
	}
	stale := formal(s, "CHANGES_REQUESTED", 3, 30)
	stale.Head = oid("c")
	d = Evaluate(s, p, []FormalReview{a, stale}, []LocalReview{n}, nil, now)
	if d.PolicyMet || !slices.Contains(d.Reasons, "formal_changes_requested") {
		t.Fatalf("a new head cannot dismiss a prior unresolved formal change request: %+v", d)
	}
	duplicateConflict := a
	duplicateConflict.AccountID = 30
	d = Evaluate(s, p, []FormalReview{a, duplicateConflict}, []LocalReview{n}, nil, now)
	if d.PolicyMet || !slices.Contains(d.Reasons, "formal_review_evidence_conflict") {
		t.Fatalf("conflicting replay must not produce green result: %+v", d)
	}
}

func TestIndependentReviewRequiresVerifiedDistinctNodeAndAccount(t *testing.T) {
	s, p := snapshot(), reviewPolicy()
	f := formal(s, "APPROVED", 1, 20)
	for _, tc := range []struct {
		name    string
		change  func(*LocalReview)
		unknown bool
	}{
		{"same host", func(n *LocalReview) { n.NodeID = s.DevelopmentNode }, false},
		{"shared github account on other host", func(n *LocalReview) { n.AccountID = s.AuthorAccountID }, false},
		{"shared execution identity on other host", func(n *LocalReview) { n.Principal = s.AuthorPrincipal }, false},
		{"unknown account", func(n *LocalReview) { n.AccountID = 0 }, true},
		{"unknown principal", func(n *LocalReview) { n.Principal = "" }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := nodeReview(s)
			tc.change(&n)
			d := Evaluate(s, p, []FormalReview{f}, []LocalReview{n}, nil, now)
			if d.PolicyMet || d.IndependentNode || tc.unknown && d.UnknownReviewerIdentities != 1 || !tc.unknown && d.SelfChecks != 1 {
				t.Fatalf("unsafe independent review: %+v", d)
			}
		})
	}
	p.RequireNode = false
	h := nodeReview(s)
	h.Kind = "human"
	h.NodeID = ""
	h.Stopped = false
	h.ReadOnly = false
	d := Evaluate(s, p, nil, []LocalReview{h}, nil, now)
	if d.PolicyMet || !d.InternalHuman || d.FormalApprovals != 0 || !slices.Contains(d.Reasons, "formal_github_approval_required") {
		t.Fatalf("internal human approval must not impersonate formal GitHub approval: %+v", d)
	}
	p.RequireNode = true
	p.ReviewNode = "host-c"
	d = Evaluate(s, p, []FormalReview{f}, []LocalReview{nodeReview(s)}, nil, now)
	if d.PolicyMet || !slices.Contains(d.Reasons, "independent_node_review_required") {
		t.Fatalf("wrong designated independent reviewer accepted: %+v", d)
	}
}

func TestLocalReviewReobservationDoesNotEraseUnresolvedIssues(t *testing.T) {
	s, p := snapshot(), reviewPolicy()
	a := nodeReview(s)
	negative := a
	negative.ReceiptID = "run-review-older"
	negative.Verdict = "changes_requested"
	negative.FinishedAt = now.Add(-time.Second)
	f := formal(s, "APPROVED", 1, 20)
	d := Evaluate(s, p, []FormalReview{f}, []LocalReview{a, negative, a}, nil, now)
	if !d.PolicyMet {
		t.Fatalf("new accepted receipt may supersede old receipt on same round with no remaining blockers: %+v", d)
	}
	s.UnresolvedIssues = true
	d = Evaluate(s, p, []FormalReview{f}, []LocalReview{a, negative}, nil, now)
	if d.PolicyMet || !slices.Contains(d.Reasons, "blocking_issues_unresolved") {
		t.Fatalf("changing a receipt cannot clear a separately retained issue: %+v", d)
	}
	s.UnresolvedIssues = false
	conflict := a
	conflict.Verdict = "changes_requested"
	d = Evaluate(s, p, []FormalReview{f}, []LocalReview{a, conflict}, nil, now)
	if d.PolicyMet || !slices.Contains(d.Reasons, "local_review_evidence_conflict") {
		t.Fatalf("conflicting duplicate receipt accepted: %+v", d)
	}
}

func TestTrustedCloudNeedsExactEnrolledIdentityAndFixedBase(t *testing.T) {
	s, p := snapshot(), reviewPolicy()
	p.AllowCloud = true
	p.RequireNode = false
	p.RequireCloud = true
	p.CloudProviders = []domain.ExternalReviewPolicy{{Provider: "codex", ActorID: 101, AppID: 202, Kinds: []string{"code_review"}, CheckNames: map[string]string{"code_review": "Codex code"}}}
	r := domain.ExternalReview{Provider: "codex", Kind: "code_review", ActorID: 101, AppID: 202, ReportID: 44, ReportUpdatedAt: now, Commit: s.Head, CheckID: 55, CheckName: "Codex code", State: "success", CheckState: "success", ReportState: "success", URL: "https://github.com/example/synthetic/pull/19#issuecomment-44"}
	c := CloudReview{Target: s.Target, Report: r, ReceiptVerified: true}
	f := formal(s, "APPROVED", 1, 20)
	d := Evaluate(s, p, []FormalReview{f}, nil, []CloudReview{c, c}, now)
	if !d.PolicyMet || !d.TrustedCloud || d.IndependentNode {
		t.Fatalf("same exact trusted cloud receipt should be reused with no additional node: %+v", d)
	}
	d = Evaluate(s, p, nil, nil, []CloudReview{c}, now)
	if d.PolicyMet || !d.TrustedCloud || d.FormalApprovals != 0 {
		t.Fatalf("cloud pass is not formal GitHub approval: %+v", d)
	}
	for _, tc := range []struct {
		name   string
		change func(*CloudReview)
	}{
		{"stale base", func(c *CloudReview) { c.Base = oid("c") }},
		{"wrong report head", func(c *CloudReview) { c.Report.Commit = oid("c") }},
		{"unknown app", func(c *CloudReview) { c.Report.AppID = 999 }},
		{"comment only", func(c *CloudReview) { c.Report.CheckID = 0 }},
		{"wrong PR link", func(c *CloudReview) { c.Report.URL = "https://github.com/example/synthetic/pull/20#issuecomment-44" }},
		{"lookalike site", func(c *CloudReview) {
			c.Report.URL = "https://github.example/example/synthetic/pull/19#issuecomment-44"
		}},
		{"missing observed evidence", func(c *CloudReview) { c.ReceiptVerified = false }},
		{"report/check mismatch", func(c *CloudReview) { c.Report.CheckState = "failure" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := c
			tc.change(&item)
			d := Evaluate(s, p, []FormalReview{f}, nil, []CloudReview{item}, now)
			if d.PolicyMet || d.TrustedCloud {
				t.Fatalf("unsafe trusted evidence accepted: %+v", d)
			}
		})
	}
	p.RequireNode = true
	d = Evaluate(s, p, []FormalReview{f}, nil, []CloudReview{c}, now)
	if d.PolicyMet || !d.TrustedCloud || !slices.Contains(d.Reasons, "independent_node_review_required") {
		t.Fatalf("cloud evidence cannot satisfy additionally required node review: %+v", d)
	}
}

func TestFormalHumanOnlyPolicy(t *testing.T) {
	s := snapshot()
	p := Policy{RequireHuman: true, GitHubApprovals: 1, MaxObservationAge: time.Minute}
	d := Evaluate(s, p, []FormalReview{formal(s, "APPROVED", 1, 20)}, nil, nil, now)
	if !d.PolicyMet || d.InternalHuman || d.IndependentNode || d.FormalApprovals != 1 {
		t.Fatalf("verified formal human review meets human mode without disguising its source: %+v", d)
	}
}

func TestCurrentPermissionLossCannotResurrectOlderGreen(t *testing.T) {
	s, p := snapshot(), reviewPolicy()
	f := formal(s, "APPROVED", 1, 20)
	n := nodeReview(s)
	revoked := f
	revoked.ID = 2
	revoked.PermissionVerified = false
	d := Evaluate(s, p, []FormalReview{f, revoked}, []LocalReview{n}, nil, now)
	if d.PolicyMet || d.FormalApprovals != 0 {
		t.Fatalf("unverified newer formal verdict revived initial approval: %+v", d)
	}
	review := n
	review.ReceiptID = "new"
	review.FinishedAt = now
	n.FinishedAt = now.Add(-time.Second)
	review.RoleAuthorized = false
	d = Evaluate(s, p, []FormalReview{f}, []LocalReview{n, review}, nil, now)
	if d.PolicyMet || d.IndependentNode {
		t.Fatalf("later role revocation cannot revive older local review: %+v", d)
	}
}
