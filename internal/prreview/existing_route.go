package prreview

// ExistingRouteFacts is a read-only projection of the current fixed candidate,
// not a grant. Callers must derive booleans from an authoritative transaction,
// never from a user request or PR text. A preview cannot claim a Run.
type ExistingRouteFacts struct {
	LinkCurrent, ExplicitReviewAuthority, CandidateAuthority bool
	FixedSourceStopped, ValidationVerified, RoleReadOnly     bool
	TaskState, CandidateState, ExistingVerdict               string
	TaskHasActiveRun, PublicationUnsettled, ProjectPaused    bool
	ReviewBudgetAvailable, RouteNodeAvailable                bool
	DevelopmentNode, BoundReviewNode, RequestedNode          string
	AuthorPrincipal, ReviewerPrincipal                       string
}

// ExistingRouteDecision only explains whether the current, pre-existing route
// is eligible for ordinary application claim processing. It cannot modify the
// route, change an existing verdict, or grant an execution or new retry.
type ExistingRouteDecision struct {
	State, Reason string
}

func PreviewExistingRoute(f ExistingRouteFacts) ExistingRouteDecision {
	blocked := func(reason string) ExistingRouteDecision { return ExistingRouteDecision{"blocked", reason} }
	if !f.LinkCurrent || !f.CandidateAuthority || !f.ExplicitReviewAuthority {
		return blocked("fixed_candidate_or_authorization_unverified")
	}
	if f.TaskHasActiveRun || f.PublicationUnsettled || f.ProjectPaused || !f.FixedSourceStopped {
		return blocked("execution_or_publication_not_quiescent")
	}
	if f.ExistingVerdict != "" {
		return blocked("existing_verdict_requires_original_recovery_gate")
	}
	if f.TaskState != "awaiting_integration" || f.CandidateState != "reviewing" || !f.ValidationVerified {
		return blocked("fixed_candidate_not_review_ready")
	}
	if !f.ReviewBudgetAvailable {
		return blocked("review_budget_unavailable")
	}
	if f.DevelopmentNode == "" || f.BoundReviewNode == "" || f.RequestedNode != f.BoundReviewNode {
		return blocked("fixed_candidate_review_route_not_prebound")
	}
	if f.RequestedNode == f.DevelopmentNode || f.AuthorPrincipal == "" || f.ReviewerPrincipal == "" || f.AuthorPrincipal == f.ReviewerPrincipal {
		return ExistingRouteDecision{"manual_review", "independent_reviewer_identity_unverified"}
	}
	if !f.RoleReadOnly || !f.RouteNodeAvailable {
		return blocked("review_role_or_environment_unavailable")
	}
	return ExistingRouteDecision{"existing_route_pending", "ordinary_claim_gate_still_required"}
}
