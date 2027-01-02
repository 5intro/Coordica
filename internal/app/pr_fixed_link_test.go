package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestPRFixedCandidateLinkNeverInheritsByObservation(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, e := store.Open(filepath.Join(dir, "fixed-link.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s := New(db, dir)
	now := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	ownerActor := Actor{ID: "owner", Role: "owner"}
	nodeActor := Actor{ID: "node_a", NodeID: "node_a", Role: "node"}
	p := domain.Project{ID: "project-fixture", RepositoryURL: "https://github.com/owner/repo", TargetBranch: "main"}
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	cfg := domain.PRInspectionConfig{ProjectID: p.ID, Version: 1, Enabled: true, Repository: "owner/repo", RepositoryID: 42}
	card := domain.PRInspectionCard{ID: prCardID(p.ID, 42, 9), ProjectID: p.ID, Version: 1, Summary: domain.PRInspectionSummary{RepositoryID: 42, Number: 9, URL: "https://github.com/owner/repo/pull/9", Head: head, Base: base, HeadBranch: "member/ordinary", BaseBranch: "main", State: "open"}, LatestRound: &domain.PRInspectionRound{Head: head, Base: base, ObservedAt: now}}
	existing := domain.Task{ID: "task_1", Version: 1, DevelopmentNodeID: "node_a", ApprovedVersion: 1, AuthorizationVersion: 1}
	if e = db.Update(ctx, func(tx *store.Tx) error {
		if e := tx.Put("project", "project", p); e != nil {
			return e
		}
		if e := tx.Put(prInspectionConfigKind, p.ID, cfg); e != nil {
			return e
		}
		if e := tx.Put("task", existing.ID, existing); e != nil {
			return e
		}
		return tx.Put(prInspectionCardKind, card.ID, card)
	}); e != nil {
		t.Fatal(e)
	}
	w := &PRInspection{Service: s}
	if _, e = w.FixedCandidateLink(ctx, nodeActor, card.ID); e == nil {
		t.Fatal("node inspected owner link")
	}
	status, e := w.FixedCandidateLink(ctx, ownerActor, card.ID)
	if e != nil || status.State != "unbound" || status.Proposed != nil {
		t.Fatal(e, status)
	}
	if _, e = w.ConfirmFixedCandidateLink(ctx, ownerActor, "guess", card.ID, domain.PRFixedCandidateLinkRequest{Expected: domain.PRFixedCandidateFence{CardID: card.ID, Head: head, TaskID: existing.ID}}); e == nil {
		t.Fatal("unbound link accepted")
	}
	card.Binding = &domain.PRInspectionBinding{TaskID: existing.ID, NodeID: "node_a", Actor: "owner", At: now}
	card.Version++
	if e = db.Update(ctx, func(tx *store.Tx) error { return tx.Put(prInspectionCardKind, card.ID, card) }); e != nil {
		t.Fatal(e)
	}
	status, e = w.FixedCandidateLink(ctx, ownerActor, card.ID)
	if e != nil || status.State != "unverified" || status.Proposed != nil {
		t.Fatal(e, status)
	}
	// A guessed task or missing fixed candidate never generates a link,
	// task, run, candidate, repair allowance, or publication authority.
	if _, e = w.ConfirmFixedCandidateLink(ctx, ownerActor, "missing", card.ID, domain.PRFixedCandidateLinkRequest{Expected: domain.PRFixedCandidateFence{CardID: card.ID, Head: head, TaskID: existing.ID, OriginalNodeID: "node_a"}}); e == nil {
		t.Fatal("missing candidate accepted")
	}
	if e = db.View(ctx, func(tx *store.Tx) error {
		tasks, e := store.List[domain.Task](tx, "task")
		if e != nil {
			return e
		}
		runs, e := store.List[domain.Run](tx, "run")
		if e != nil {
			return e
		}
		candidates, e := store.List[domain.Candidate](tx, "candidate")
		if e != nil {
			return e
		}
		links, e := store.List[domain.PRFixedCandidateLinkReceipt](tx, prFixedLinkHistoryKind)
		if e != nil {
			return e
		}
		if len(tasks) != 1 || tasks[0].Version != existing.Version || tasks[0].MaxRepairs != 0 || len(runs) != 0 || len(candidates) != 0 || len(links) != 0 {
			t.Fatal("observation unexpectedly changed work")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestPRFixedCandidateLinkExactHostedFixtureAndHeldAuthority(t *testing.T) {
	f, h := hostedFixture(t)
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
		if e = tx.Put(prInspectionConfigKind, p.ID, domain.PRInspectionConfig{ProjectID: p.ID, Version: 1, Enabled: true, Repository: "owner/repo", RepositoryID: 42}); e != nil {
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
		return tx.Put("run", r.ID, r)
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
	// A task hold does not grant admission and does not destroy the verified
	// read-only relationship. Updated task version requires reconfirmation.
	if e = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var task domain.Task
		if e := tx.Get("task", before.ID, &task); e != nil {
			return e
		}
		if task.Version != before.Version || task.AuthorizationVersion != before.AuthorizationVersion || task.Repairs != before.Repairs {
			return domain.Fail("conflict", "link changed task")
		}
		task.HoldReason = "human_decision"
		task.Version++
		return tx.Put("task", task.ID, task)
	}); e != nil {
		t.Fatal(e)
	}
	if _, e = w.ConfirmFixedCandidateLink(ctx, f.owner, "stale", card.ID, domain.PRFixedCandidateLinkRequest{Expected: expected}); e == nil {
		t.Fatal("stale fence accepted")
	}
	status, e = w.FixedCandidateLink(ctx, f.owner, card.ID)
	if e != nil || status.Proposed == nil || status.State != "stale" || !strings.Contains(status.Reason, "当前执行门禁未满足") {
		t.Fatal(e, status)
	}
	if _, e = w.ConfirmFixedCandidateLink(ctx, f.owner, "held-link", card.ID, domain.PRFixedCandidateLinkRequest{Expected: *status.Proposed}); e != nil {
		t.Fatal(e)
	}
	if e = f.s.DB.View(ctx, func(tx *store.Tx) error {
		var task domain.Task
		if e := tx.Get("task", before.ID, &task); e != nil {
			return e
		}
		if task.HoldReason != "human_decision" || task.Repairs != before.Repairs || task.AuthorizationVersion != before.AuthorizationVersion {
			return domain.Fail("conflict", "held link modified authorization")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	// A Runner advisory round cannot promote the link; cannot substitute for Center.
	card.LatestRound.Source = "runner"
	card.Version++
	if e = f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put(prInspectionCardKind, card.ID, card) }); e != nil {
		t.Fatal(e)
	}
	status, e = w.FixedCandidateLink(ctx, f.owner, card.ID)
	if e != nil || status.Proposed != nil || status.State != "stale" {
		t.Fatal(e, status)
	}
	if h.merges != 0 {
		t.Fatal("read-only linkage initiated merge")
	}
}
