package prreview

import (
	"testing"
	"time"
)

func TestPrincipalBinding(t *testing.T) {
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	s := PrincipalScope{ProjectID: "proj-a", RepositoryID: 12, ProjectPolicyVersion: 3, ConfigVersion: 4, NodeID: "node-a"}
	o := ViewerObservation{Scope: s, AccountID: 10, ReceiptID: "receipt-old", ObservedAt: now.Add(-time.Minute), ValidUntil: now.Add(time.Minute), Current: true}
	b := PrincipalBinding{Scope: s, AccountID: 10, Version: 1, OwnerActorID: "owner", ConfirmedReceiptID: o.ReceiptID, ConfirmedObservationAt: o.ObservedAt, ConfirmedAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Hour)}
	for _, tc := range []struct {
		name, want string
		update     func(*PrincipalScope, *PrincipalBinding, *ViewerObservation)
	}{
		{"matching", "owner_binding_matches_observation", func(*PrincipalScope, *PrincipalBinding, *ViewerObservation) {}},
		{"renewed", "owner_binding_matches_observation", func(_ *PrincipalScope, _ *PrincipalBinding, o *ViewerObservation) {
			o.ReceiptID = "receipt-renewed"
			o.ObservedAt = now
		}},
		{"rotated", "observed_account_changed", func(_ *PrincipalScope, _ *PrincipalBinding, o *ViewerObservation) { o.AccountID = 20 }},
		{"missing", "unknown_current_observation", func(_ *PrincipalScope, _ *PrincipalBinding, o *ViewerObservation) { o.AccountID = 0 }},
		{"stale", "unknown_current_observation", func(_ *PrincipalScope, _ *PrincipalBinding, o *ViewerObservation) { o.Current = false }},
		{"expired_observation", "unknown_current_observation", func(_ *PrincipalScope, _ *PrincipalBinding, o *ViewerObservation) { o.ValidUntil = now }},
		{"revoked", "binding_stale_or_revoked", func(_ *PrincipalScope, b *PrincipalBinding, _ *ViewerObservation) { b.Revoked = true }},
		{"expired_binding", "binding_stale_or_revoked", func(_ *PrincipalScope, b *PrincipalBinding, _ *ViewerObservation) { b.ExpiresAt = now }},
		{"unconfirmed_actor", "binding_stale_or_revoked", func(_ *PrincipalScope, b *PrincipalBinding, _ *ViewerObservation) { b.OwnerActorID = "" }},
		{"policy_changed", "binding_stale_or_revoked", func(s *PrincipalScope, _ *PrincipalBinding, o *ViewerObservation) {
			s.ProjectPolicyVersion++
			o.Scope = *s
		}},
		{"config_changed", "binding_stale_or_revoked", func(s *PrincipalScope, _ *PrincipalBinding, o *ViewerObservation) { s.ConfigVersion++; o.Scope = *s }},
		{"other_project", "unknown_current_observation", func(s *PrincipalScope, _ *PrincipalBinding, _ *ViewerObservation) { s.ProjectID = "proj-b" }},
		{"other_node", "unknown_current_observation", func(s *PrincipalScope, _ *PrincipalBinding, _ *ViewerObservation) { s.NodeID = "node-b" }},
		{"older_receipt", "observation_precedes_confirmation", func(_ *PrincipalScope, _ *PrincipalBinding, o *ViewerObservation) {
			o.ObservedAt = o.ObservedAt.Add(-time.Second)
		}},
		{"replacement_at_same_time", "observation_precedes_confirmation", func(_ *PrincipalScope, _ *PrincipalBinding, o *ViewerObservation) { o.ReceiptID = "other-receipt" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, c, d := s, b, o
			tc.update(&a, &c, &d)
			if got := EvaluatePrincipalBinding(a, &c, d, now); got.State != tc.want {
				t.Fatalf("got %+v", got)
			}
		})
	}
	if got := EvaluatePrincipalBinding(s, nil, o, now); got.State != "unconfirmed" {
		t.Fatal(got)
	}
	s2, o2, b2 := s, o, b
	s2.NodeID = "node-b"
	o2.Scope, b2.Scope = s2, s2
	if got := ComparePrincipalBindings(s, nil, o, s2, nil, o2, now); !got.SharedAccount || got.State != "same_observed_account" {
		t.Fatal(got)
	}
	o2.AccountID, b2.AccountID = 20, 20
	if got := ComparePrincipalBindings(s, &b, o, s2, &b2, o2, now); got.SharedAccount || got.State != "distinct_owner_bound_accounts_observed_only" {
		t.Fatal(got)
	}
	if got := ComparePrincipalBindings(s, &b, o, s2, nil, o2, now); got.State != "different_observed_accounts_unconfirmed" {
		t.Fatal(got)
	}
	s2, o2.Scope, b2.Scope = s, s, s
	if got := ComparePrincipalBindings(s, &b, o, s2, &b2, o2, now); got.State != "same_node_conflicting_observation" {
		t.Fatal(got)
	}
}
