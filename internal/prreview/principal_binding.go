package prreview

import (
	"time"

	"coordica/internal/domain"
)

// PrincipalScope fences advisory identity metadata to one project's current
// repository and policy/config. Node IDs come from authenticated Center facts.
// A different project or reconfiguration requires a new confirmation.
type PrincipalScope struct {
	ProjectID            string `json:"project_id"`
	RepositoryID         int64  `json:"repository_id"`
	ProjectPolicyVersion int64  `json:"project_policy_version"`
	ConfigVersion        int64  `json:"config_version"`
	NodeID               string `json:"node_id"`
}

func (s PrincipalScope) valid() bool {
	return domain.ChatIdentifier.MatchString(s.ProjectID) && s.RepositoryID > 0 && s.ProjectPolicyVersion > 0 && s.ConfigVersion > 0 && domain.ChatIdentifier.MatchString(s.NodeID)
}
func (s PrincipalScope) sameProject(other PrincipalScope) bool {
	s.NodeID, other.NodeID = "", ""
	return s == other
}

// ViewerObservation is derived from an authenticated, current Center-stored
// Runner patrol receipt (never a request payload, client-declared flag, or
// GitHub comment). Even such a receipt is advisory, not execution attestation.
type ViewerObservation struct {
	Scope      PrincipalScope `json:"scope"`
	AccountID  int64          `json:"account_id"`
	ReceiptID  string         `json:"receipt_id"`
	ObservedAt time.Time      `json:"observed_at"`
	ValidUntil time.Time      `json:"valid_until"`
	Current    bool           `json:"current"`
}

func (o ViewerObservation) valid(now time.Time) bool {
	return o.Scope.valid() && o.AccountID > 0 && o.ReceiptID != "" && o.Current && !o.ObservedAt.IsZero() && !now.IsZero() && !now.Before(o.ObservedAt) && now.Before(o.ValidUntil)
}

// PrincipalBinding is a proposed schema for a versioned explicit Owner audit
// receipt. It contains no credentials. It must be populated by the Owner-only
// authoritative transaction, not accepted solely because a client sets fields.
// It intentionally does not assert who executed a model, wrote a commit, or
// supplied an external review. This component does not store or authorize it.
type PrincipalBinding struct {
	Scope                  PrincipalScope `json:"scope"`
	AccountID              int64          `json:"account_id"`
	Version                int64          `json:"version"`
	OwnerActorID           string         `json:"owner_actor_id"`
	ConfirmedReceiptID     string         `json:"confirmed_receipt_id"`
	ConfirmedObservationAt time.Time      `json:"confirmed_observation_at"`
	ConfirmedAt            time.Time      `json:"confirmed_at"`
	ExpiresAt              time.Time      `json:"expires_at"`
	Revoked                bool           `json:"revoked"`
}

// PrincipalStatus is advisory only. BoundDistinct is deliberately not named
// independent: even explicitly matched distinct /user receipts cannot prove
// the actual author/reviewer identity at execution time.
type PrincipalStatus struct {
	State         string
	AccountID     int64
	SharedAccount bool
}

// EvaluatePrincipalBinding verifies a stored owner binding against the latest
// exact current receipt. The confirmation source must already be durably
// verified by the adapter; this pure component does not validate DB provenance.
func EvaluatePrincipalBinding(scope PrincipalScope, b *PrincipalBinding, o ViewerObservation, now time.Time) PrincipalStatus {
	if !scope.valid() || !o.valid(now) || o.Scope != scope {
		return PrincipalStatus{State: "unknown_current_observation"}
	}
	if b == nil {
		return PrincipalStatus{State: "unconfirmed", AccountID: o.AccountID}
	}
	if b.Revoked || b.Scope != scope || b.Version <= 0 || b.AccountID <= 0 || b.OwnerActorID == "" || b.ConfirmedReceiptID == "" || b.ConfirmedObservationAt.IsZero() || b.ConfirmedAt.IsZero() || b.ConfirmedObservationAt.After(b.ConfirmedAt) || now.Before(b.ConfirmedAt) || !now.Before(b.ExpiresAt) {
		return PrincipalStatus{State: "binding_stale_or_revoked", AccountID: o.AccountID}
	}
	if o.ObservedAt.Before(b.ConfirmedObservationAt) || (o.ObservedAt.Equal(b.ConfirmedObservationAt) && o.ReceiptID != b.ConfirmedReceiptID) {
		return PrincipalStatus{State: "observation_precedes_confirmation", AccountID: o.AccountID}
	}
	if b.AccountID != o.AccountID {
		return PrincipalStatus{State: "observed_account_changed", AccountID: o.AccountID}
	}
	return PrincipalStatus{State: "owner_binding_matches_observation", AccountID: o.AccountID}
}

// ComparePrincipalBindings flags proven observed equality even without binding.
// Distinct numeric IDs remain advisory even with both explicit bindings.
func ComparePrincipalBindings(aScope PrincipalScope, aBinding *PrincipalBinding, a ViewerObservation, bScope PrincipalScope, bBinding *PrincipalBinding, b ViewerObservation, now time.Time) PrincipalStatus {
	if !aScope.sameProject(bScope) || !aScope.valid() || !bScope.valid() {
		return PrincipalStatus{State: "unknown_scope"}
	}
	x, y := EvaluatePrincipalBinding(aScope, aBinding, a, now), EvaluatePrincipalBinding(bScope, bBinding, b, now)
	if x.AccountID <= 0 || y.AccountID <= 0 {
		return PrincipalStatus{State: "unknown_current_observation"}
	}
	if x.AccountID == y.AccountID {
		return PrincipalStatus{State: "same_observed_account", SharedAccount: true}
	}
	if aScope.NodeID == bScope.NodeID {
		return PrincipalStatus{State: "same_node_conflicting_observation"}
	}
	if x.State == "owner_binding_matches_observation" && y.State == "owner_binding_matches_observation" {
		return PrincipalStatus{State: "distinct_owner_bound_accounts_observed_only"}
	}
	return PrincipalStatus{State: "different_observed_accounts_unconfirmed"}
}
