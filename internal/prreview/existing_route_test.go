package prreview

import "testing"

func TestExistingRoutePreview(t *testing.T) {
	valid := ExistingRouteFacts{LinkCurrent: true, ExplicitReviewAuthority: true, CandidateAuthority: true,
		FixedSourceStopped: true, ValidationVerified: true, RoleReadOnly: true, TaskState: "awaiting_integration", CandidateState: "reviewing",
		ReviewBudgetAvailable: true, RouteNodeAvailable: true, DevelopmentNode: "node-a", BoundReviewNode: "node-b", RequestedNode: "node-b",
		AuthorPrincipal: "account-a", ReviewerPrincipal: "account-b"}
	for _, tc := range []struct {
		name, want string
		change     func(*ExistingRouteFacts)
	}{
		{"ordinary_prebound_route", "existing_route_pending", func(*ExistingRouteFacts) {}},
		{"unconfirmed", "blocked", func(f *ExistingRouteFacts) { f.ExplicitReviewAuthority = false }},
		{"link_drift", "blocked", func(f *ExistingRouteFacts) { f.LinkCurrent = false }},
		{"authorization_drift", "blocked", func(f *ExistingRouteFacts) { f.CandidateAuthority = false }},
		{"source_not_stopped", "blocked", func(f *ExistingRouteFacts) { f.FixedSourceStopped = false }},
		{"active_run", "blocked", func(f *ExistingRouteFacts) { f.TaskHasActiveRun = true }},
		{"unknown_publication", "blocked", func(f *ExistingRouteFacts) { f.PublicationUnsettled = true }},
		{"paused", "blocked", func(f *ExistingRouteFacts) { f.ProjectPaused = true }},
		{"old_blocked_verdict", "blocked", func(f *ExistingRouteFacts) { f.ExistingVerdict = "blocked" }},
		{"old_approval", "blocked", func(f *ExistingRouteFacts) { f.ExistingVerdict = "approve" }},
		{"validation_missing", "blocked", func(f *ExistingRouteFacts) { f.ValidationVerified = false }},
		{"budget_spent", "blocked", func(f *ExistingRouteFacts) { f.ReviewBudgetAvailable = false }},
		{"missing_route", "blocked", func(f *ExistingRouteFacts) { f.BoundReviewNode = "" }},
		{"different_target", "blocked", func(f *ExistingRouteFacts) { f.RequestedNode = "node-c" }},
		{"self_review", "manual_review", func(f *ExistingRouteFacts) { f.BoundReviewNode, f.RequestedNode = "node-a", "node-a" }},
		{"same_principal", "manual_review", func(f *ExistingRouteFacts) { f.ReviewerPrincipal = "account-a" }},
		{"unknown_principal", "manual_review", func(f *ExistingRouteFacts) { f.ReviewerPrincipal = "" }},
		{"not_read_only", "blocked", func(f *ExistingRouteFacts) { f.RoleReadOnly = false }},
		{"offline", "blocked", func(f *ExistingRouteFacts) { f.RouteNodeAvailable = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			facts := valid
			tc.change(&facts)
			got := PreviewExistingRoute(facts)
			if got.State != tc.want || got.Reason == "" {
				t.Fatalf("got %+v", got)
			}
		})
	}
}
