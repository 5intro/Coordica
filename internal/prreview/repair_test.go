package prreview

import (
	"testing"
	"time"

	"coordica/internal/domain"
)

func repairContext() RepairContext {
	s := snapshot()
	finished := now.Add(-time.Second)
	t := domain.Task{ID: "task-1", Version: 4, State: "awaiting_integration", CurrentCandidateID: "candidate-1", ApprovedVersion: 2, AuthorizationVersion: s.Authorization,
		AllowedPaths: []string{"src/**"}, MaxRepairs: 6, Repairs: 1, BaselineVersion: 1, BaselineDigest: "baseline",
		GoalVersion: 4, GoalAuthorizationVersion: 5, RequirementRevisions: map[string]int64{"req": 3}}
	p := domain.Project{ID: "project", PolicyVersion: s.PolicyVersion, ProtectedPaths: []string{"src/private/**"}}
	b := Binding{Target: s.Target, Version: 8, TaskID: t.ID, NodeID: "host-a", Authorization: s.Authorization, PolicyVersion: s.PolicyVersion, Verified: true}
	fixed := domain.Candidate{ID: t.CurrentCandidateID, Version: 6, TaskID: t.ID, SourceRunID: "run-1", State: "ready_to_land", AuthorizationVersion: s.Authorization, PolicyVersion: s.PolicyVersion,
		BaselineVersion: t.BaselineVersion, BaselineDigest: t.BaselineDigest, Base: oid("d"), Head: oid("e"), Commit: s.Head, Main: s.Base}
	origin := domain.Run{ID: fixed.SourceRunID, Version: 7, TaskID: t.ID, NodeID: b.NodeID, Kind: "implement", State: "succeeded", Quiescent: true, FinishedAt: &finished,
		Head: fixed.Head, AuthorizationVersion: s.Authorization, PolicyVersion: s.PolicyVersion, BaselineVersion: t.BaselineVersion, BaselineDigest: t.BaselineDigest,
		GoalVersion: t.GoalVersion, GoalAuthorizationVersion: t.GoalAuthorizationVersion, RequirementRevisions: map[string]int64{"req": 3}}
	return RepairContext{Snapshot: s, Binding: b, Issue: RepairIssue{Target: s.Target, StableID: "github-thread-opaque-id", Episode: 1, Version: 2, Authorization: s.Authorization, PolicyVersion: s.PolicyVersion, EvidenceID: "review-evidence-2", Path: "src/widget.ts", State: "open", SourceVerified: true, CodeDefect: true},
		Task: t, Project: p, Node: domain.Node{ID: b.NodeID}, FixedCandidate: fixed, OriginRun: origin, ResolvedDevelopmentNodeID: b.NodeID, RequestedNodeID: b.NodeID,
		ExpectedBindingVersion: b.Version, ExpectedIssueVersion: 2, ExpectedTaskVersion: t.Version, ExpectedCandidateVersion: fixed.Version, ExpectedOriginRunVersion: origin.Version, ObservationMaxAge: time.Minute, AutomationEnabled: true, AutoRepairAuthorized: true, ScopeVerified: true, MaterialVerified: true, QuiescenceVerified: true,
		NoUnknownPublication: true, OriginalNodeReady: true, TimeBudgetAllows: true, ReservationLookupComplete: true}
}
func TestFixedInputRepairIsOnlyAdvisoryAndStableForEpisode(t *testing.T) {
	c := repairContext()
	d := EvaluateRepair(c, now)
	if !d.Eligible || d.NodeID != "host-a" || d.InputHead != c.Snapshot.Head || d.ReservationKey == "" {
		t.Fatalf("exact approved repair should be eligible for guarded transaction: %+v", d)
	}
	repeat := EvaluateRepair(c, now)
	if repeat != d || c.Task.Repairs != 1 {
		t.Fatalf("read-only decision changed history/identity: %+v", repeat)
	}
	// A duplicate event or new head cannot mint another key for the same
	// open issue episode. Only an explicit source re-open changes the epoch.
	newTarget := c.Snapshot.Target
	newTarget.Head = oid("c")
	key, ok := ReservationKey(newTarget, c.Issue.StableID, c.Issue.Episode)
	if !ok || key != d.ReservationKey {
		t.Fatal("new head duplicated existing issue reservation")
	}
	key, ok = ReservationKey(newTarget, c.Issue.StableID, c.Issue.Episode+1)
	if !ok || key == d.ReservationKey {
		t.Fatal("explicit re-open must create distinct reservation episode")
	}
	changedRepo := newTarget
	changedRepo.RepositoryID++
	key, _ = ReservationKey(changedRepo, c.Issue.StableID, c.Issue.Episode)
	if key == d.ReservationKey {
		t.Fatal("cross-repository issue identity aliased")
	}
	c.ExistingIssueReservation = true
	if after := EvaluateRepair(c, now); after.Eligible || after.Reason != "issue_repair_already_reserved_or_unknown" {
		t.Fatalf("duplicate repair allowed after durable reservation: %+v", after)
	}
}

func TestPRRepairPreservesExistingAuthorizationAndExactMaterial(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*RepairContext)
		want   string
	}{
		{"reading failed", func(c *RepairContext) { c.Complete = false }, "current_review_unavailable"},
		{"project pause", func(c *RepairContext) { c.Project.Paused = true }, "automatic_repair_not_authorized"},
		{"automation disabled", func(c *RepairContext) { c.AutomationEnabled = false }, "automatic_repair_not_authorized"},
		{"no owner permission", func(c *RepairContext) { c.AutoRepairAuthorized = false }, "automatic_repair_not_authorized"},
		{"import is not binding", func(c *RepairContext) { c.Binding.Verified = false }, "binding_or_authority_changed"},
		{"task version changed", func(c *RepairContext) { c.Task.Version++ }, "binding_or_authority_changed"},
		{"binding version changed", func(c *RepairContext) { c.Binding.Version++ }, "binding_or_authority_changed"},
		{"authorization changed", func(c *RepairContext) { c.Task.AuthorizationVersion++ }, "binding_or_authority_changed"},
		{"policy changed", func(c *RepairContext) { c.Project.PolicyVersion++ }, "binding_or_authority_changed"},
		{"missing task", func(c *RepairContext) { c.Binding.TaskID = "" }, "binding_or_authority_changed"},
		{"new head changed without approval", func(c *RepairContext) { c.Snapshot.Head = oid("c") }, "binding_or_authority_changed"},
		{"closed or resolved thread", func(c *RepairContext) { c.Issue.State = "resolved_external" }, "current_code_defect_unverified"},
		{"issue version changed", func(c *RepairContext) { c.Issue.Version++ }, "current_code_defect_unverified"},
		{"issue authority changed", func(c *RepairContext) { c.Issue.Authorization++ }, "current_code_defect_unverified"},
		{"missing source evidence identity", func(c *RepairContext) { c.Issue.EvidenceID = "" }, "current_code_defect_unverified"},
		{"comment no proof", func(c *RepairContext) { c.Issue.SourceVerified = false }, "current_code_defect_unverified"},
		{"only missing evidence", func(c *RepairContext) { c.Issue.CodeDefect = false }, "current_code_defect_unverified"},
		{"unsafe path", func(c *RepairContext) { c.Issue.Path = "../private" }, "current_code_defect_unverified"},
		{"wildcard", func(c *RepairContext) { c.Issue.Path = "src/**" }, "current_code_defect_unverified"},
		{"protected path", func(c *RepairContext) { c.Issue.Path = "src/private/a.go" }, "finding_outside_authorized_scope"},
		{"out of scope", func(c *RepairContext) { c.Issue.Path = "test/widget.ts" }, "finding_outside_authorized_scope"},
		{"goal scope not verified", func(c *RepairContext) { c.ScopeVerified = false }, "task_scope_not_verified"},
		{"missing stable issue ID", func(c *RepairContext) { c.Issue.StableID = "" }, "issue_identity_missing"},
		{"dedup lookup failed", func(c *RepairContext) { c.ReservationLookupComplete = false }, "issue_repair_already_reserved_or_unknown"},
		{"manual pause", func(c *RepairContext) { c.Task.HoldReason = "paused" }, "task_or_publication_not_quiescent"},
		{"unknown prior stop", func(c *RepairContext) { c.QuiescenceVerified = false }, "task_or_publication_not_quiescent"},
		{"unknown remote write", func(c *RepairContext) { c.NoUnknownPublication = false }, "task_or_publication_not_quiescent"},
		{"active run", func(c *RepairContext) { c.Task.CurrentRunID = "run-new" }, "task_or_publication_not_quiescent"},
		{"repair budget exhausted", func(c *RepairContext) { c.Task.Repairs = c.Task.MaxRepairs }, "repair_budget_unavailable"},
		{"time exhausted", func(c *RepairContext) { c.TimeBudgetAllows = false }, "repair_budget_unavailable"},
		{"different node", func(c *RepairContext) { c.RequestedNodeID = "host-b" }, "original_node_unavailable"},
		{"original offline", func(c *RepairContext) { c.OriginalNodeReady = false }, "original_node_unavailable"},
		{"original revoked", func(c *RepairContext) { c.Node.Revoked = true }, "original_node_unavailable"},
		{"candidate version changed", func(c *RepairContext) { c.FixedCandidate.Version++ }, "fixed_pr_input_or_stop_unverified"},
		{"source version changed", func(c *RepairContext) { c.OriginRun.Version++ }, "fixed_pr_input_or_stop_unverified"},
		{"missing candidate", func(c *RepairContext) { c.FixedCandidate.ID = "" }, "fixed_pr_input_or_stop_unverified"},
		{"landed candidate", func(c *RepairContext) { c.FixedCandidate.State = "landed" }, "fixed_pr_input_or_stop_unverified"},
		{"missing digest verification", func(c *RepairContext) { c.MaterialVerified = false }, "fixed_pr_input_or_stop_unverified"},
		{"changed frozen base", func(c *RepairContext) { c.FixedCandidate.Main = oid("c") }, "fixed_pr_input_or_stop_unverified"},
		{"wrong source node", func(c *RepairContext) { c.OriginRun.NodeID = "host-other" }, "fixed_pr_input_or_stop_unverified"},
		{"source not stopped", func(c *RepairContext) { c.OriginRun.Quiescent = false }, "fixed_pr_input_or_stop_unverified"},
		{"source authority mismatch", func(c *RepairContext) { c.OriginRun.AuthorizationVersion++ }, "fixed_pr_input_or_stop_unverified"},
		{"source requirement mismatch", func(c *RepairContext) { c.OriginRun.RequirementRevisions["req"]++ }, "fixed_pr_input_or_stop_unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := repairContext()
			tc.mutate(&c)
			d := EvaluateRepair(c, now)
			if d.Eligible || d.Reason != tc.want || d.ReservationKey != "" {
				t.Fatalf("expected %s, got %+v", tc.want, d)
			}
		})
	}
}
