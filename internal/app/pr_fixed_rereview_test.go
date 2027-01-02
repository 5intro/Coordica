package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"reflect"
	"testing"
)

func TestPRFixedReReviewDiagnosticNeverChangesAuthority(t *testing.T) {
	f, before, c, prior := blockedReviewInputFixture(t)
	ctx := context.Background()
	before.ReviewNodeID = "node_reviewer_fixture"
	if e := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		if e := tx.Put("node", before.ReviewNodeID, domain.Node{ID: before.ReviewNodeID}); e != nil {
			return e
		}
		if e := tx.Put("task", before.ID, before); e != nil {
			return e
		}
		var r domain.Run
		if e := tx.Get("run", prior.Run.ID, &r); e != nil {
			return e
		}
		r.NodeID = before.ReviewNodeID
		return tx.Put("run", r.ID, r)
	}); e != nil {
		t.Fatal(e)
	}
	fence := domain.PRFixedCandidateFence{Mode: "hosted_exact_binding", OriginalNodeID: f.node.NodeID}
	if e := f.s.DB.View(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		cases := []struct {
			name, want string
			mutate     func(*domain.Task, *domain.Project, *domain.Candidate, *domain.PRFixedCandidateFence)
		}{
			{"normal", "independent_identity_unverified", func(*domain.Task, *domain.Project, *domain.Candidate, *domain.PRFixedCandidateFence) {}},
			{"only content", "content_only", func(_ *domain.Task, _ *domain.Project, _ *domain.Candidate, l *domain.PRFixedCandidateFence) {
				l.Mode = "ordinary_git_content_only"
			}},
			{"paused project", "project_paused", func(_ *domain.Task, p *domain.Project, _ *domain.Candidate, _ *domain.PRFixedCandidateFence) {
				p.Paused = true
			}},
			{"active", "task_not_idle", func(t *domain.Task, _ *domain.Project, _ *domain.Candidate, _ *domain.PRFixedCandidateFence) {
				t.CurrentRunID = "active"
			}},
			{"approved", "publication_or_approval", func(_ *domain.Task, _ *domain.Project, c *domain.Candidate, _ *domain.PRFixedCandidateFence) {
				c.ApprovedCommit = c.Commit
			}},
			{"missing reviewer", "reviewer_unbound", func(t *domain.Task, _ *domain.Project, _ *domain.Candidate, _ *domain.PRFixedCandidateFence) {
				t.ReviewNodeID = ""
			}},
			{"author reviewer", "same_node_self_check", func(t *domain.Task, _ *domain.Project, _ *domain.Candidate, l *domain.PRFixedCandidateFence) {
				t.ReviewNodeID = l.OriginalNodeID
			}},
			{"zero retry", "retry_budget", func(t *domain.Task, _ *domain.Project, _ *domain.Candidate, _ *domain.PRFixedCandidateFence) {
				t.MaxRetries = t.Retries
			}},
			{"substantive verdict", "verdict_not_retryable", func(_ *domain.Task, _ *domain.Project, c *domain.Candidate, _ *domain.PRFixedCandidateFence) {
				r := *c.Review
				r.Verdict = "changes_requested"
				c.Review = &r
			}},
		}
		for _, v := range cases {
			task, project, cand, link := before, p, c, fence
			v.mutate(&task, &project, &cand, &link)
			got, e := prFixedReReviewStatus(tx, task, project, cand, link)
			if e != nil || got.Code != v.want {
				t.Fatalf("%s: %v %+v", v.name, e, got)
			}
			if v.name == "normal" && got.LegacyRecovery != "retry-review-input" {
				t.Fatal("missing narrow legacy route", got)
			}
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	after := f.snapshot(t)
	if len(after.Tasks) != 1 || len(after.Candidates) != 1 || !reflect.DeepEqual(after.Tasks[0], before) || !reflect.DeepEqual(after.Candidates[0], c) {
		t.Fatal("diagnostic changed authority or review evidence")
	}
	if e := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		return tx.Put("intent", "fixture-intent", domain.Intent{ID: "fixture-intent", CandidateID: c.ID, State: "pending"})
	}); e != nil {
		t.Fatal(e)
	}
	if e := f.s.DB.View(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		out, e := prFixedReReviewStatus(tx, before, p, c, fence)
		if e != nil || out.Code != "publication_intent" {
			t.Fatal(out, e)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
