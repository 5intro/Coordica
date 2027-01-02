package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"reflect"
	"strings"
	"testing"
)

func TestPRFixedReviewIntentOwnerOnlyAndNoExecution(t *testing.T) {
	f, _ := hostedFixture(t)
	sf := &serviceFixture{s: f.s, owner: f.owner, node: f.node}
	reviewer := sf.recoveryNode(t, "Reviwer", 1)
	ctx := context.Background()
	// Fixture only: bind the exact existing task to its already registered node.
	if e := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		tasks, e := store.List[domain.Task](tx, "task")
		if e != nil {
			return e
		}
		task := tasks[0]
		task.DevelopmentNodeID = f.node.NodeID
		return tx.Put("task", task.ID, task)
	}); e != nil {
		t.Fatal(e)
	}
	f.implement(t, "src/feature.txt")
	if e := f.w.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	c := f.candidate(t)
	if c.PullRequest == nil || c.Commit == "" {
		t.Fatal("fixture PR not yet available", c.State)
	}
	var card domain.PRInspectionCard
	var before domain.Task
	if e := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		// The isolated local transport already produced the fixed candidate;
		// all following actions are DB-only and no Github calls are made.
		p.RepositoryURL = "https://github.com/owner/repo"
		if e = tx.Put("project", p.ID, p); e != nil {
			return e
		}
		if e = tx.Put(prInspectionConfigKind, p.ID, domain.PRInspectionConfig{ProjectID: p.ID, Version: 1, Enabled: true, Repository: "owner/repo", RepositoryID: 42, IntervalSeconds: 60}); e != nil {
			return e
		}
		if e = tx.Get("task", c.TaskID, &before); e != nil {
			return e
		}
		card = domain.PRInspectionCard{ID: prCardID(p.ID, 42, c.PullRequest.Number), ProjectID: p.ID, Version: 1,
			Summary:     domain.PRInspectionSummary{RepositoryID: 42, HeadRepositoryID: 42, Number: c.PullRequest.Number, URL: c.PullRequest.URL, Head: c.Commit, Base: c.Main, HeadBranch: c.PullRequest.Branch, BaseBranch: p.TargetBranch, State: "open"},
			Binding:     &domain.PRInspectionBinding{TaskID: before.ID, NodeID: f.node.NodeID, Actor: f.owner.ID, At: f.s.Now()},
			LatestRound: &domain.PRInspectionRound{Source: "center", Head: c.Commit, Base: c.Main, ObservedAt: f.s.Now()}}
		return tx.Put(prInspectionCardKind, card.ID, card)
	}); e != nil {
		t.Fatal(e)
	}
	// In this test-only fixture canonical GitHub identity is substituted for
	// local bare Git transport. Seed the matching approved normative baseline
	// and its exact version on the synthetic task/candidate/receipt; no live
	// project or production authorization is altered.
	seedReadyBaseline(t, f.s)
	if e := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		v, e := initialization(tx)
		if e != nil {
			return e
		}
		before.BaselineVersion, before.BaselineDigest = v.Version, v.Digest
		if e = tx.Put("task", before.ID, before); e != nil {
			return e
		}
		c.BaselineVersion, c.BaselineDigest = v.Version, v.Digest
		if e = tx.Put("candidate", c.ID, c); e != nil {
			return e
		}
		var r domain.Run
		if e = tx.Get("run", c.SourceRunID, &r); e != nil {
			return e
		}
		r.BaselineVersion, r.BaselineDigest = v.Version, v.Digest
		if e = tx.Put("run", r.ID, r); e != nil {
			return e
		}
		var validation domain.Run
		if e = tx.Get("run", c.CheckRunID, &validation); e != nil {
			return e
		}
		validation.BaselineVersion, validation.BaselineDigest = v.Version, v.Digest
		if e = tx.Put("run", validation.ID, validation); e != nil {
			return e
		}
		var n domain.Node
		if e = tx.Get("node", reviewer.NodeID, &n); e != nil {
			return e
		}
		n.LastSeen = f.s.Now()
		n.Capabilities = recoveryCapabilities("codex")
		n.Capabilities[0].ReadOnly = true
		n.Capabilities[0].Review = true
		return tx.Put("node", n.ID, n)
	}); e != nil {
		t.Fatal(e)
	}

	w := &PRInspection{Service: f.s}
	status, e := w.FixedCandidateLink(ctx, f.owner, card.ID)
	if e != nil || status.Proposed == nil || status.Proposed.Mode != "hosted_exact_binding" || status.State != "linkable" {
		t.Fatal(e, status)
	}
	expected := *status.Proposed
	data, e := w.ConfirmFixedCandidateLink(ctx, f.owner, "confirm-live", card.ID, domain.PRFixedCandidateLinkRequest{Expected: expected})
	if e != nil {
		t.Fatal(e)
	}
	rec := itDecode[domain.PRFixedCandidateLinkReceipt](t, data, nil)
	status, e = w.FixedCandidateLink(ctx, f.owner, card.ID)
	if e != nil || status.State != "linked" || status.Confirmed == nil || status.Confirmed.ID != rec.ID {
		t.Fatal(e, status)
	}
	preview, e := w.FixedReviewIntentStatus(ctx, f.owner, card.ID, reviewer.NodeID)
	if e != nil || preview.Proposed == nil || preview.State != "intent_only" || preview.IndependentExecutionVerified {
		t.Fatal(e, preview)
	}
	if preview.Proposed.IdentityState != "actual_execution_identity_unverified" || preview.Proposed.RouteState != "candidate_scoped_route_not_implemented" {
		t.Fatal(preview)
	}
	in := PRFixedReviewIntentRequest{Expected: *preview.Proposed, Reason: "Owner requests consideration"}
	if _, e = w.RecordFixedReviewIntent(ctx, reviewer, "node-forbidden", card.ID, in); e == nil {
		t.Fatal("node wrote owner intent")
	}
	wrong := in
	wrong.Expected.Link.Head = strings.Repeat("c", 40)
	if _, e = w.RecordFixedReviewIntent(ctx, f.owner, "wrong-head", card.ID, wrong); e == nil {
		t.Fatal("stale head accepted")
	}
	raw, e := w.RecordFixedReviewIntent(ctx, f.owner, "record-review-intent", card.ID, in)
	if e != nil {
		t.Fatal(e)
	}
	saved := itDecode[PRFixedReviewIntentRecord](t, raw, nil)
	if saved.State != "recorded_not_dispatched" || saved.Version != 1 {
		t.Fatal(saved)
	}
	again, e := w.RecordFixedReviewIntent(ctx, f.owner, "record-review-intent", card.ID, in)
	if e != nil || string(raw) != string(again) {
		t.Fatal("no idempotency", e)
	}
	if _, e = w.RecordFixedReviewIntent(ctx, f.owner, "another-key", card.ID, in); e == nil {
		t.Fatal("duplicate intent")
	}
	var recordedTask domain.Task
	var recordedCandidate domain.Candidate
	if e = f.s.DB.View(ctx, func(tx *store.Tx) error {
		if e := tx.Get("task", before.ID, &recordedTask); e != nil {
			return e
		}
		if e := tx.Get("candidate", c.ID, &recordedCandidate); e != nil {
			return e
		}
		hist, e := store.List[PRFixedReviewIntentRecord](tx, prFixedReviewIntentHistoryKind)
		if e != nil {
			return e
		}
		if len(hist) != 1 {
			t.Fatal("duplicate history")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(before, recordedTask) || !reflect.DeepEqual(c, recordedCandidate) {
		t.Fatal("intent modified task or candidate")
	}
	if e = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var n domain.Node
		if e := tx.Get("node", reviewer.NodeID, &n); e != nil {
			return e
		}
		n.Revoked = true
		return tx.Put("node", n.ID, n)
	}); e != nil {
		t.Fatal(e)
	}
	preview, e = w.FixedReviewIntentStatus(ctx, f.owner, card.ID, reviewer.NodeID)
	if e != nil || preview.State != "reviewer_unavailable" || preview.IntentCurrent {
		t.Fatal(e, preview)
	}
	if _, e = w.RecordFixedReviewIntent(ctx, f.owner, "record-review-intent", card.ID, in); e == nil {
		t.Fatal("replay revived revoked intent")
	}
}
