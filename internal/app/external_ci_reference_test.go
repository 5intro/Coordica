package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"strings"
	"testing"
)

func TestExternalCIReferenceUsesOnlyPersistedExactHead(t *testing.T) {
	ctx := context.Background()
	f := newServiceFixture(t)
	head := strings.Repeat("a", 40)
	c := domain.Candidate{ID: "candidate-fixture", TaskID: "task-fixture", Version: 1, Commit: head, State: "reviewing", PullRequest: &domain.PullRequestStatus{Head: head, State: "open", Number: 7, SyncedAt: f.s.Now(), Checks: []domain.RemoteCheck{{ID: 17, AppID: 24, Name: "unit", State: "success", URL: "https://github.com/example/repo/commit/" + head + "/checks"}}}}
	if e := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		p.RepositoryURL = "https://github.com/example/repo"
		if e = tx.Put("project", p.ID, p); e != nil {
			return e
		}
		return tx.Put("candidate", c.ID, c)
	}); e != nil {
		t.Fatal(e)
	}
	in := domain.ExternalCIReferenceRequest{ExpectedVersion: 1, ExpectedCommit: head, CheckID: 17, AppID: 24, Context: "unit"}
	if _, err := f.s.ReferenceExternalCI(ctx, f.node, "foreign", c.ID, in); err == nil {
		t.Fatal("node imported reference")
	}
	bad := in
	bad.ExpectedCommit = strings.Repeat("b", 40)
	if _, err := f.s.ReferenceExternalCI(ctx, f.owner, "wrong-head", c.ID, bad); err == nil {
		t.Fatal("wrong head accepted")
	}
	bad = in
	bad.AppID = 99
	if _, err := f.s.ReferenceExternalCI(ctx, f.owner, "wrong-app", c.ID, bad); err == nil {
		t.Fatal("wrong source accepted")
	}
	raw, err := f.s.ReferenceExternalCI(ctx, f.owner, "good", c.ID, in)
	ref := itDecode[domain.TestExecution](t, raw, err)
	if ref.ExternalCI == nil || ref.ExternalCI.ObservedState != "success" || ref.Result != "unknown" || len(ref.Checks) != 0 || ref.Commit != head {
		t.Fatal("untrusted aggregate turned into passing tests", ref)
	}
	same, err := f.s.ReferenceExternalCI(ctx, f.owner, "different-key", c.ID, in)
	if err != nil || string(same) != string(raw) {
		t.Fatal("duplicate not deduplicated", err)
	}
	rows, err := f.s.TestExecutions(ctx, f.owner)
	if err != nil || len(rows) != 1 || rows[0].ID != ref.ID {
		t.Fatal(rows, err)
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		var current domain.Candidate
		if e := tx.Get("candidate", c.ID, &current); e != nil {
			return e
		}
		if current.Version != c.Version || current.State != c.State {
			t.Fatal("reference modified candidate", current)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
