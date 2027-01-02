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

func TestPRInternalHumanReviewExactVersionDedupAndStale(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "review.db")
	db, e := store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	s := New(db, dir)
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	ownerActor := Actor{ID: "owner", Role: "owner"}
	nodeActor := Actor{ID: "node", NodeID: "node", Role: "node"}
	p := domain.Project{ID: "p", RepositoryURL: "https://github.com/owner/repo", PolicyVersion: 1, TargetBranch: "main"}
	if e = db.Update(ctx, func(tx *store.Tx) error { return tx.Put("project", "project", p) }); e != nil {
		t.Fatal(e)
	}
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	h := &inspectionFixtureHost{summary: domain.PRInspectionSummary{RepositoryID: 42, Number: 9, Head: head, Base: base, HeadBranch: "ordinary", BaseBranch: "main", State: "open", AuthorID: 10, UpdatedAt: now}, round: domain.PRInspectionRound{Head: head, Base: base, ObservedAt: now}}
	w := &PRInspection{Service: s, Host: h}
	if _, e = w.Configure(ctx, ownerActor, "enable", domain.PRInspectionSettings{Enabled: true, IntervalSeconds: 60}); e != nil {
		t.Fatal(e)
	}
	scan := func() {
		t.Helper()
		h.round.ObservedAt = now
		if e = w.Tick(ctx); e != nil {
			t.Fatal(e)
		}
	}
	scan()
	id := prCardID(p.ID, 42, 9)
	status := func() PRInternalHumanReviewStatus {
		t.Helper()
		v, err := w.InternalHumanReviewStatus(ctx, ownerActor, id, 0)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := status()
	if !v.RecordAvailable || v.Version != 0 || v.CurrentDecision != nil {
		t.Fatal(v)
	}
	in := PRInternalHumanReviewInput{ExpectedCardVersion: v.CardVersion, ExpectedVersion: v.Version, ProjectID: v.ProjectID, RepositoryID: v.RepositoryID, PolicyVersion: v.PolicyVersion, ConfigVersion: v.ConfigVersion, Head: v.Head, Base: v.Base, Kind: "approve", Note: "Owner observed the specified comparison"}
	if _, err := w.RecordInternalHumanReview(ctx, nodeActor, "denied", id, in); err == nil {
		t.Fatal("node wrote owner opinion")
	}
	if _, err := w.InternalHumanReviewStatus(ctx, nodeActor, id, 0); err == nil {
		t.Fatal("node read owner opinion")
	}
	wrong := in
	wrong.Head = strings.Repeat("f", 40)
	if _, err := w.RecordInternalHumanReview(ctx, ownerActor, "wrong", id, wrong); err == nil {
		t.Fatal("wrong head accepted")
	}
	wrong = in
	wrong.ProjectID = "foreign"
	if _, err := w.RecordInternalHumanReview(ctx, ownerActor, "wrong-project", id, wrong); err == nil {
		t.Fatal("foreign project accepted")
	}
	raw, e := w.RecordInternalHumanReview(ctx, ownerActor, "approve", id, in)
	if e != nil {
		t.Fatal(e)
	}
	again, e := w.RecordInternalHumanReview(ctx, ownerActor, "approve", id, in)
	if e != nil || string(raw) != string(again) {
		t.Fatal("idempotency", e)
	}
	again, e = w.RecordInternalHumanReview(ctx, ownerActor, "duplicate-click", id, in)
	if e != nil || string(raw) != string(again) {
		t.Fatal("duplicate click", e)
	}
	v = status()
	if v.CurrentDecision == nil || v.CurrentDecision.Kind != "approve" || v.Version != 1 || len(v.Events) != 1 || v.FormalGitHubApproval || v.IndependentExecutionVerified {
		t.Fatal(v)
	}
	if _, e = w.RecordInternalHumanReview(ctx, ownerActor, "conflict", id, wrong); e == nil {
		t.Fatal("foreign write")
	}
	note := in
	note.ExpectedVersion = 1
	note.Kind = "comment"
	note.Note = "Separate observation"
	if _, e = w.RecordInternalHumanReview(ctx, ownerActor, "comment", id, note); e != nil {
		t.Fatal(e)
	}
	v = status()
	if v.CurrentDecision == nil || v.CurrentDecision.Kind != "approve" || v.Version != 2 || len(v.Events) != 2 {
		t.Fatal("comment overwrote decision", v)
	}
	change := note
	change.ExpectedVersion = 2
	change.Kind = "changes_requested"
	change.Note = "Product defect remains"
	if _, e = w.RecordInternalHumanReview(ctx, ownerActor, "change", id, change); e != nil {
		t.Fatal(e)
	}
	v = status()
	if v.CurrentDecision.Kind != "changes_requested" || v.Version != 3 || len(v.Events) != 3 {
		t.Fatal(v)
	}
	audit, e := w.ReviewAudit(ctx, ownerActor, id, 0, 0)
	if e != nil || audit.ReviewPolicyMet || audit.FormalApprovalsVerified != 0 {
		t.Fatal("internal opinion altered real gates", e, audit)
	}
	// Identical polling does not erase the opinion.
	now = now.Add(time.Minute)
	scan()
	if v = status(); v.CurrentDecision == nil {
		t.Fatal("unchanged observation invalidated opinion", v)
	}
	// New head invalidates it, including a later return to the same old SHA.
	now = now.Add(time.Minute)
	h.summary.Head = strings.Repeat("c", 40)
	h.summary.UpdatedAt = now
	h.round.Head = h.summary.Head
	scan()
	v = status()
	if v.CurrentDecision != nil || v.PreviousDecision == nil || v.State != "previous_opinion_stale" {
		t.Fatal(v)
	}
	if _, e = w.RecordInternalHumanReview(ctx, ownerActor, "approve", id, in); e == nil {
		t.Fatal("stale lost-response replay accepted")
	}
	now = now.Add(time.Minute)
	h.summary.Head = head
	h.summary.UpdatedAt = now
	h.round.Head = head
	scan()
	if v = status(); v.CurrentDecision != nil {
		t.Fatal("reverted head incorrectly revived prior opinion", v)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	db, e = store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s.DB = db
	v = status()
	if v.CurrentDecision != nil || len(v.Events) != 3 || v.Version != 3 {
		t.Fatal("history lost across restart", v)
	}
	if e = db.View(ctx, func(tx *store.Tx) error {
		tasks, err := store.List[domain.Task](tx, "task")
		if err != nil {
			return err
		}
		runs, err := store.List[domain.Run](tx, "run")
		if err != nil {
			return err
		}
		if len(tasks) > 0 || len(runs) > 0 {
			t.Fatal("human opinion generated execution")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
