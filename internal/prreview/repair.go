package prreview

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"strings"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
)

// Binding is a versioned explicit Owner/Center binding from a PR to a
// previously authorized task and development node. Its identity remains fixed
// through a retry; import or inspection alone cannot establish this grant.
type Binding struct {
	Target
	Version       int64
	TaskID        string
	NodeID        string
	Authorization int64
	PolicyVersion int64
	Verified      bool
}

// RepairIssue is a stable issue episode from the server's authenticated finding
// index. Only a verified, concrete code finding on this exact comparison can
// suggest a repair. Report bodies, emojis, and missing evidence do not qualify.
// Episode changes only for an explicit re-open, not a reply, re-scan or new SHA.
type RepairIssue struct {
	Target
	StableID       string
	Episode        int64
	Version        int64
	Authorization  int64
	PolicyVersion  int64
	EvidenceID     string
	Path           string
	State          string
	CodeDefect     bool
	SourceVerified bool
}

// RepairContext is loaded behind the existing Center authorization/claim
// boundary. The *_Verified fields are server-derived results of existing
// material, scope, stop and gate checks, never submitted by a PR or Runner.
type RepairContext struct {
	Snapshot
	Binding
	Issue                     RepairIssue
	Task                      domain.Task
	Project                   domain.Project
	Node                      domain.Node
	FixedCandidate            domain.Candidate
	OriginRun                 domain.Run
	ResolvedDevelopmentNodeID string
	RequestedNodeID           string
	ExpectedBindingVersion    int64
	ExpectedIssueVersion      int64
	ExpectedTaskVersion       int64
	ExpectedCandidateVersion  int64
	ExpectedOriginRunVersion  int64
	ObservationMaxAge         time.Duration
	AutomationEnabled         bool
	AutoRepairAuthorized      bool
	ScopeVerified             bool
	MaterialVerified          bool
	QuiescenceVerified        bool
	NoUnknownPublication      bool
	OriginalNodeReady         bool
	TimeBudgetAllows          bool
	ReservationLookupComplete bool
	ExistingIssueReservation  bool
}

// RepairDecision is a candidate for the existing guarded task-repair command,
// not a reservation or scheduling side effect. The caller must re-evaluate in
// the same transaction as its durable uniqueness reservation, using its
// versioned authority and original immutable material.
type RepairDecision struct {
	Eligible       bool
	Reason         string
	ReservationKey string
	NodeID         string
	InputHead      string
}

// ReservationKey is stable across duplicate reports/replies, retries of a GET,
// restarts, and new submissions of the same issue episode. The repository, PR,
// stable issue ID and explicit episode are the deduplication domain; a new head
// is not permission to repeat an automatically assigned repair.
func ReservationKey(target Target, issueID string, episode int64) (string, bool) {
	if !target.Valid() || !domain.ChatText(issueID, 256, true) || episode <= 0 {
		return "", false
	}
	key, err := json.Marshal(struct {
		Repository int64
		PR         int
		Issue      string
		Episode    int64
	}{target.RepositoryID, target.Number, issueID, episode})
	if err != nil {
		return "", false
	}
	digest := sha256.Sum256(key)
	return "prrepair_" + hex.EncodeToString(digest[:]), true
}

func EvaluateRepair(c RepairContext, now time.Time) RepairDecision {
	fail := func(reason string) RepairDecision { return RepairDecision{Reason: reason} }
	s, b, i, t, p, n, fixed, run := c.Snapshot, c.Binding, c.Issue, c.Task, c.Project, c.Node, c.FixedCandidate, c.OriginRun
	if !validSnapshot(s, now, c.ObservationMaxAge) || s.State != "open" || s.Draft || s.AuthorAccountID <= 0 {
		return fail("current_review_unavailable")
	}
	if p.Paused || !c.AutomationEnabled || !c.AutoRepairAuthorized {
		return fail("automatic_repair_not_authorized")
	}
	if !b.Verified || b.Target != s.Target || b.Version <= 0 || b.Version != c.ExpectedBindingVersion ||
		b.TaskID == "" || b.TaskID != t.ID || b.NodeID == "" ||
		b.Authorization <= 0 || b.Authorization != s.Authorization || b.Authorization != t.AuthorizationVersion ||
		b.PolicyVersion <= 0 || b.PolicyVersion != s.PolicyVersion || p.PolicyVersion != b.PolicyVersion ||
		t.Version <= 0 || t.Version != c.ExpectedTaskVersion || t.ApprovedVersion <= 0 || (t.DevelopmentNodeID != "" && t.DevelopmentNodeID != b.NodeID) {
		return fail("binding_or_authority_changed")
	}
	if i.Target != s.Target || !i.SourceVerified || !i.CodeDefect || i.Version <= 0 || i.Version != c.ExpectedIssueVersion ||
		i.Authorization != t.AuthorizationVersion || i.PolicyVersion != p.PolicyVersion || !domain.ChatText(i.EvidenceID, 256, true) ||
		(i.State != "open" && i.State != "reopened") || gitops.ValidatePath(i.Path) != nil ||
		strings.ContainsAny(i.Path, "*?[:<>\"|\r\n") || strings.Contains(i.Path, "..") {
		return fail("current_code_defect_unverified")
	}
	key, ok := ReservationKey(s.Target, i.StableID, i.Episode)
	if !ok {
		return fail("issue_identity_missing")
	}
	if !c.ReservationLookupComplete || c.ExistingIssueReservation {
		return fail("issue_repair_already_reserved_or_unknown")
	}
	if t.State != "awaiting_integration" || t.Verification != nil || t.ScopeContinuation != nil ||
		t.CodexPilotNodeID != "" || t.HoldReason != "" || t.RequirementHoldReason != "" ||
		t.CurrentRunID != "" || t.ReservedSeconds != 0 || !c.QuiescenceVerified || !c.NoUnknownPublication {
		return fail("task_or_publication_not_quiescent")
	}
	if t.Repairs < 0 || t.MaxRepairs <= t.Repairs || !c.TimeBudgetAllows {
		return fail("repair_budget_unavailable")
	}
	if n.ID != b.NodeID || n.ID != s.DevelopmentNode || n.ID != c.ResolvedDevelopmentNodeID ||
		n.ID != c.RequestedNodeID || n.Revoked || n.DisabledNewWork || n.Draining || !c.OriginalNodeReady {
		return fail("original_node_unavailable")
	}
	if !c.ScopeVerified {
		return fail("task_scope_not_verified")
	}
	scope, err := gitops.NewScope(t.AllowedPaths, p.ProtectedPaths)
	if err != nil {
		return fail("task_scope_not_verified")
	}
	result := scope.Check([]string{i.Path})
	if !result.Allowed || len(result.Protected) != 0 {
		return fail("finding_outside_authorized_scope")
	}
	// The retained work input is explicitly the PR's current head and base,
	// not the moving main checkout. The existing production stop receipt
	// and fixed candidate identities must be verified before scheduling.
	if !c.MaterialVerified || fixed.ID == "" || fixed.ID != t.CurrentCandidateID || fixed.Version <= 0 || fixed.Version != c.ExpectedCandidateVersion ||
		(fixed.State != "ready_to_land" && fixed.State != "reviewing" && fixed.State != "review_only") ||
		fixed.TaskID != t.ID || fixed.AuthorizationVersion != t.AuthorizationVersion ||
		fixed.PolicyVersion != p.PolicyVersion || fixed.BaselineVersion != t.BaselineVersion ||
		fixed.BaselineDigest != t.BaselineDigest || fixed.Commit != s.Head || fixed.Main != s.Base ||
		!validOID(fixed.Base) || !validOID(fixed.Head) || run.ID == "" || run.ID != fixed.SourceRunID || run.Version <= 0 || run.Version != c.ExpectedOriginRunVersion ||
		run.TaskID != t.ID || run.NodeID != b.NodeID || run.Kind != "implement" ||
		run.State != "succeeded" || !run.Quiescent || run.FinishedAt == nil || run.FinishedAt.IsZero() || now.Before(*run.FinishedAt) ||
		run.AuthorizationVersion != t.AuthorizationVersion || run.PolicyVersion != p.PolicyVersion ||
		run.Head != fixed.Head || run.GoalVersion != t.GoalVersion ||
		run.GoalAuthorizationVersion != t.GoalAuthorizationVersion || run.BaselineVersion != t.BaselineVersion ||
		run.BaselineDigest != t.BaselineDigest || !maps.Equal(run.RequirementRevisions, t.RequirementRevisions) {
		return fail("fixed_pr_input_or_stop_unverified")
	}
	return RepairDecision{Eligible: true, Reason: "eligible_for_guarded_repair", ReservationKey: key,
		NodeID: b.NodeID, InputHead: s.Head}
}
