package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestPRReviewAuditPreservesIssueIdentityAndInternalRequest(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "pr-audit.db")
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
	root := domain.PRInspectionComment{ID: 100, ThreadID: 100, AuthorID: 30, Kind: "inline", Path: "src/a.go", Line: 1, Commit: head, UpdatedAt: now}
	reply := root
	reply.ID = 101
	nested := reply
	nested.ID = 102
	nested.ThreadID = 101
	orphan := reply
	orphan.ID = 103
	orphan.ThreadID = 999
	h := &inspectionFixtureHost{summary: domain.PRInspectionSummary{RepositoryID: 42, Number: 9, Head: head, Base: base, HeadBranch: "ordinary", BaseBranch: "main", State: "open", AuthorID: 10, UpdatedAt: now}, round: domain.PRInspectionRound{Head: head, Base: base, ObservedAt: now, Reviews: []domain.PRInspectionReview{{ID: 1, AuthorID: 20, State: "APPROVED", Commit: head}}, Comments: []domain.PRInspectionComment{root, reply, nested, orphan}}}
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
	audit := func() domain.PRReviewAudit {
		t.Helper()
		v, e := w.ReviewAudit(ctx, ownerActor, id, 0, 0)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	a := audit()
	if !a.CurrentObservation || a.ReviewPolicyMet || a.FormalApprovalsVerified != 0 || a.ApprovalEventsObserved != 1 || len(a.Issues) != 1 || len(a.Events) != 1 || a.UnlinkedInlineComments != 1 || a.Issues[0].CommentCount != 3 || a.Issues[0].RepairState != "code_defect_not_verified_no_reservation" {
		t.Fatalf("bad initial audit %+v", a)
	}
	key := a.Issues[0].ReservationPreview
	if key == "" {
		t.Fatal("missing stable reservation preview")
	}
	if _, e = w.ReviewAudit(ctx, nodeActor, id, 0, 0); e == nil {
		t.Fatal("node saw owner-only project data")
	}
	in := domain.PRReviewHumanRequestInput{ExpectedVersion: a.CardVersion, Head: a.Head, Base: a.Base, Reason: "review this exact comparison"}
	if _, e = w.RequestHumanReview(ctx, nodeActor, "denied", id, in); e == nil {
		t.Fatal("node obtained owner request authority")
	}
	if _, e = w.RequestHumanReview(ctx, ownerActor, "one", id, in); e != nil {
		t.Fatal(e)
	}
	if _, e = w.RequestHumanReview(ctx, ownerActor, "two", id, in); e != nil {
		t.Fatal(e)
	}
	a = audit()
	if a.HumanRequest == nil || a.HumanRequest.State != "recorded_not_sent" || a.HumanRequestAvailable {
		t.Fatal(a)
	}
	now = now.Add(time.Minute)
	scan()
	a = audit()
	if len(a.Issues) != 1 || len(a.Events) != 1 || a.Issues[0].Version != 1 || a.Issues[0].ReservationPreview != key {
		t.Fatal("duplicate observation changed issue episode", a)
	}
	newReply := reply
	newReply.ID = 104
	newReply.UpdatedAt = now
	h.round.Comments = append(h.round.Comments, newReply)
	now = now.Add(time.Minute)
	scan()
	a = audit()
	if len(a.Issues) != 1 || len(a.Events) != 2 || a.Issues[0].Version != 2 || a.Issues[0].ReservationPreview != key {
		t.Fatal("reply created duplicate issue", a)
	}
	// New head/base and missing comments retain history. The prior request
	// remains recorded under the old comparison and does not apply now.
	now = now.Add(time.Minute)
	h.summary.Head = strings.Repeat("c", 40)
	h.summary.Base = strings.Repeat("d", 40)
	h.summary.UpdatedAt = now
	h.round.Head, h.round.Base, h.round.Comments = h.summary.Head, h.summary.Base, nil
	scan()
	a = audit()
	if a.HumanRequest != nil || !a.HumanRequestAvailable || len(a.Issues) != 1 || a.Issues[0].State != "needs_recheck" || a.Issues[0].ReservationPreview != key || len(a.Events) != 2 {
		t.Fatal("history erased or old request reused", a)
	}
	if _, e = w.RequestHumanReview(ctx, ownerActor, "old", id, in); e == nil {
		t.Fatal("old comparison request accepted")
	}
	now = now.Add(time.Minute)
	h.readErr = errors.New("network")
	scan()
	a = audit()
	if a.CurrentObservation || a.HumanRequestAvailable || a.ReviewPolicyMet || len(a.Issues) != 1 {
		t.Fatal("network failure discarded history or granted action", a)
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
	a = audit()
	if len(a.Issues) != 1 || len(a.Events) != 2 || a.Issues[0].ReservationPreview != key {
		t.Fatal("restart lost issue index", a)
	}
	if e = db.View(ctx, func(tx *store.Tx) error {
		requests, e := store.List[domain.PRReviewHumanRequest](tx, prReviewRequestKind)
		if e != nil {
			return e
		}
		runs, e := store.List[domain.Run](tx, "run")
		if e != nil {
			return e
		}
		tasks, e := store.List[domain.Task](tx, "task")
		if e != nil {
			return e
		}
		if len(requests) != 1 || len(runs) != 0 || len(tasks) != 0 {
			t.Fatal("advisory audit unexpectedly created request duplicates or work")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestPRReviewProviderHeadEvidenceNeedsExactCurrentFencedReceipt(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, e := store.Open(filepath.Join(dir, "provider.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	pol := domain.ExternalReviewPolicy{Provider: "codex", ActorID: 12, AppID: 34, Kinds: []string{"code_review"}, CheckNames: map[string]string{"code_review": "Codex code"}}
	p := domain.Project{Publication: &domain.PublicationPolicy{RequiredChecks: []string{"CI"}, ReviewProviders: []domain.ExternalReviewPolicy{pol}}}
	cfg := domain.PRInspectionConfig{Repository: "owner/repo", IntervalSeconds: 60}
	tk := domain.Task{ID: "t"}
	r := domain.ExternalReview{Provider: pol.Provider, Kind: "code_review", ActorID: pol.ActorID, AppID: pol.AppID, ReportID: 56, ReportUpdatedAt: now, Commit: head, CheckID: 78, CheckName: "Codex code", State: "success", CheckState: "success", ReportState: "success", URL: "https://github.com/owner/repo/pull/9#issuecomment-56"}
	c := domain.Candidate{Commit: head, PullRequest: &domain.PullRequestStatus{Number: 9, Head: head, Base: base, Branch: "member/branch", State: "open", URL: "https://github.com/owner/repo/pull/9", ExternalReviews: []domain.ExternalReview{r}, SyncedAt: now}}
	card := domain.PRInspectionCard{Summary: domain.PRInspectionSummary{RepositoryID: 42, Number: 9, Head: head, Base: base, HeadBranch: "member/branch"}, LatestRound: &domain.PRInspectionRound{Checks: []domain.RemoteCheck{{ID: r.CheckID, AppID: r.AppID, Name: r.CheckName, State: r.CheckState}}}}
	id := Hash(fmt.Sprintf("%s/%s/%s/%s/%d/%d/%s", tk.ID, c.Commit, pol.Provider, r.Kind, pol.ActorID, pol.AppID, r.CheckName))
	receipt := externalReviewReceipt{CheckID: r.CheckID, State: r.CheckState, ReportID: r.ReportID, ReportUpdatedAt: r.ReportUpdatedAt, ReportState: r.ReportState}
	if e = db.Update(ctx, func(tx *store.Tx) error { return tx.Put("external_review_receipt", id, receipt) }); e != nil {
		t.Fatal(e)
	}
	check := func(want bool) {
		t.Helper()
		if e = db.View(ctx, func(tx *store.Tx) error {
			v, e := prProviderHeadEvidence(tx, p, cfg, tk, c, card, now)
			if e != nil {
				return e
			}
			if len(v) != 1 || v[0].HeadProofVerified != want || v[0].BaseProofVerified {
				t.Fatalf("invalid provider evidence %+v", v)
			}
			return nil
		}); e != nil {
			t.Fatal(e)
		}
	}
	check(true)
	card.LatestRound.Checks[0].AppID = 999
	check(false)
	card.LatestRound.Checks[0].AppID = r.AppID
	card.Summary.Base = strings.Repeat("e", 40)
	check(false)
	card.Summary.Base = base
	receipt.Invalidated = true
	if e = db.Update(ctx, func(tx *store.Tx) error { return tx.Put("external_review_receipt", id, receipt) }); e != nil {
		t.Fatal(e)
	}
	check(false)
}
