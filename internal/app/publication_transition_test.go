package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func transitionRequest(p *domain.Project, mode string) domain.PublicationTransitionRequest {
	return domain.PublicationTransitionRequest{ExpectedVersion: p.Version, Policy: domain.PublicationPolicy{Mode: mode, DeliveryMode: "center", RequiredChecks: []string{}}}
}
func transitionConfirm(v domain.PublicationTransitionPreview, in domain.PublicationTransitionRequest) domain.PublicationTransitionConfirmation {
	return domain.PublicationTransitionConfirmation{ExpectedVersion: in.ExpectedVersion, Policy: in.Policy, PreviewDigest: v.Digest, Reason: "Owner 根据完整影响确认"}
}
func transitionHasBlock(v domain.PublicationTransitionPreview, kind, id string) bool {
	return slices.ContainsFunc(v.Blockers, func(b domain.PublicationTransitionBlocker) bool { return b.Kind == kind && b.ID == id })
}
func TestPublicationTransitionPreviewStopsLiveAndUnknownActions(t *testing.T) {
	ctx := context.Background()
	f := newServiceFixture(t)
	before := f.snapshot(t)
	if _, err := f.s.PreviewPublicationTransition(ctx, f.node, transitionRequest(before.Project, "git"), true); err == nil {
		t.Fatal("node previewed private strategy")
	}
	a := f.claim(t, "live")
	if a == nil {
		t.Fatal("actual implementation missing")
	}
	var snapshot domain.Snapshot
	snapshot = f.snapshot(t)
	p := transitionRequest(snapshot.Project, "review_only")
	preview, err := f.s.PreviewPublicationTransition(ctx, f.owner, p, false)
	if err != nil || preview.Allowed || !transitionHasBlock(preview, "run", a.Run.ID) || !transitionHasBlock(preview, "project", snapshot.Project.ID) {
		t.Fatal(preview, err)
	}
	if !reflect.DeepEqual(snapshot, f.snapshot(t)) {
		t.Fatal("preview modified task or run")
	}
	if _, err = f.s.ConfirmPublicationTransition(ctx, f.owner, "unsafe", transitionConfirm(preview, p), false); err == nil {
		t.Fatal("confirmation bypassed running")
	}
	if _, err = f.s.ConfigurePublication(ctx, f.owner, "legacy-unsafe", domain.PublicationRequest{ExpectedVersion: p.ExpectedVersion, Policy: p.Policy}); err == nil {
		t.Fatal("legacy changed running policy")
	}
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var run domain.Run
		if err := tx.Get("run", a.Run.ID, &run); err != nil {
			return err
		}
		run.State, run.Quiescent = "lost", false
		if err := tx.Put("run", run.ID, run); err != nil {
			return err
		}
		return tx.Put("intent", "unknown-publication", domain.Intent{ID: "unknown-publication", State: "unknown", CandidateID: "unknown"})
	}); err != nil {
		t.Fatal(err)
	}
	preview, err = f.s.PreviewPublicationTransition(ctx, f.owner, p, false)
	if err != nil || preview.Allowed || !transitionHasBlock(preview, "run", a.Run.ID) || !transitionHasBlock(preview, "intent", "unknown-publication") {
		t.Fatal(preview, err)
	}
}

func TestPublicationTransitionFreezesVerifiedCandidateWithoutPublishing(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	f.implement(t, "src/feature.txt")
	f.reviewAndValidate(t)
	c := f.candidate(t)
	if _, err := f.s.ApproveCandidate(ctx, f.owner, "approved-old", c.ID, domain.VersionRequest{ExpectedVersion: c.Version}); err != nil {
		t.Fatal(err)
	}
	c = f.candidate(t)
	if c.ApprovedCommit != c.Commit {
		t.Fatal("expected old approval")
	}
	prior := f.snapshot(t)
	p := prior.Project
	var err error
	if _, err = f.s.ProjectAction(ctx, f.owner, "pause-migration", "pause", domain.VersionRequest{ExpectedVersion: p.Version}); err != nil {
		t.Fatal(err)
	}
	p = f.snapshot(t).Project
	in := transitionRequest(p, "review_only")
	v, err := f.s.PreviewPublicationTransition(ctx, f.owner, in, false)
	if err != nil || !v.Allowed || len(v.Candidates) != 1 || v.Candidates[0].ApprovedCommit != c.Commit || v.Candidates[0].RequestedPublisher != "review_only" {
		t.Fatal(v, err)
	}
	if _, err = f.s.ConfirmPublicationTransition(ctx, f.owner, "bad-digest", domain.PublicationTransitionConfirmation{ExpectedVersion: in.ExpectedVersion, Policy: in.Policy, PreviewDigest: fmt.Sprintf("%064d", 1), Reason: "bad"}, false); err == nil {
		t.Fatal("stale digest accepted")
	}
	// A changed approval revision invalidates the preview even when the
	// candidate's immutable commit and project version did not change.
	if _, err = f.s.ApproveCandidate(ctx, f.owner, "same-c-new-version", c.ID, domain.VersionRequest{ExpectedVersion: c.Version}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.ConfirmPublicationTransition(ctx, f.owner, "stale-preview", transitionConfirm(v, in), false); err == nil {
		t.Fatal("stale candidate changed during preview")
	}
	v, err = f.s.PreviewPublicationTransition(ctx, f.owner, in, false)
	if err != nil || !v.Allowed {
		t.Fatal(v, err)
	}
	c = f.candidate(t)
	raw, err := f.s.ConfirmPublicationTransition(ctx, f.owner, "confirmed-review-only", transitionConfirm(v, in), false)
	got := itDecode[domain.Project](t, raw, err)
	if !domain.ReviewOnlyPublication(got) || got.PolicyVersion != p.PolicyVersion || !got.Paused {
		t.Fatal(got)
	}
	frozen := f.candidate(t)
	if frozen.State != "review_only" || frozen.ApprovedCommit != "" || frozen.Version != c.Version+1 || frozen.Commit != c.Commit || frozen.Base != c.Base || frozen.Head != c.Head || frozen.Main != c.Main ||
		frozen.SourceRunID != c.SourceRunID || frozen.CheckRunID != c.CheckRunID || !reflect.DeepEqual(frozen.Review, c.Review) || !reflect.DeepEqual(frozen.Checks, c.Checks) || !reflect.DeepEqual(frozen.CheckPlan, c.CheckPlan) {
		t.Fatal("preserved exact material/approval boundary violated", frozen, c)
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		var old domain.Candidate
		if err = tx.Get("publication_frozen_candidate", fmt.Sprintf("%s_v%012d", c.ID, c.Version), &old); err != nil {
			return err
		}
		if !reflect.DeepEqual(old, c) {
			t.Fatal("old approval archive changed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a, err := f.s.PreviewCandidatePublication(ctx, f.owner, c.ID, false)
	if err != nil || a.Publisher != "review_only" || !a.PublicationBlocked || !a.RequiresPublicationApproval {
		t.Fatal(a, err)
	}
	if _, err = f.s.ApproveCandidate(ctx, f.owner, "old-approve-after-freeze", c.ID, domain.VersionRequest{ExpectedVersion: frozen.Version}); err == nil {
		t.Fatal("old approval released frozen candidate")
	}
	// Return to direct Git through a new explicit preview. Review-only
	// candidate must stay frozen and no target-branch write may occur.
	back := transitionRequest(&got, "git")
	backPreview, err := f.s.PreviewPublicationTransition(ctx, f.owner, back, false)
	if err != nil || !backPreview.Allowed || backPreview.Candidates[0].RequestedPublisher != "review_only" {
		t.Fatal(backPreview, err)
	}
	raw, err = f.s.ConfirmPublicationTransition(ctx, f.owner, "rollback-policy", transitionConfirm(backPreview, back), false)
	reverted := itDecode[domain.Project](t, raw, err)
	if reverted.Publication.Mode != "git" {
		t.Fatal(reverted)
	}
	a, err = f.s.PreviewCandidatePublication(ctx, f.owner, c.ID, false)
	if err != nil || a.Publisher != "review_only" || a.EffectivePolicy.Mode != "review_only" || a.CurrentPolicy.Mode != "git" || !a.PublicationBlocked {
		t.Fatal("rollback preview hid candidate hold", a, err)
	}
	if _, err = f.s.ProjectAction(ctx, f.owner, "resume-project", "resume", domain.VersionRequest{ExpectedVersion: reverted.Version}); err != nil {
		t.Fatal(err)
	}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	head, err := f.g.Query(ctx, f.remote, "refs/heads/main")
	if err != nil || head != f.b || !reflect.DeepEqual(frozen, f.candidate(t)) {
		t.Fatal("rollback silently published the fixed candidate", head, err)
	}
}
func TestPublicationTransitionReportsLocalCenterIneligibleAndRequiresNewAdapter(t *testing.T) {
	ctx := context.Background()
	f := newServiceFixture(t)
	s := f.snapshot(t)
	// No external access: use only the local database for a synthetic
	// GitHub configuration and local Center node identity.
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		p.RepositoryURL = "https://github.com/fixture/project"
		p.Paused = true
		if err = tx.Put("project", p.ID, p); err != nil {
			return err
		}
		var n domain.Node
		if err = tx.Get("node", f.node.NodeID, &n); err != nil {
			return err
		}
		n.LocalCenter = true
		n.NodeDeliveryRepository = "fixture/project"
		if err = tx.Put("node", n.ID, n); err != nil {
			return err
		}
		var task domain.Task
		if err = tx.Get("task", f.task.ID, &task); err != nil {
			return err
		}
		task.DevelopmentNodeID = n.ID
		return tx.Put("task", task.ID, task)
	}); err != nil {
		t.Fatal(err)
	}
	p := f.snapshot(t).Project
	in := transitionRequest(p, "github")
	in.Policy.DeliveryMode = "node"
	in.Policy.RequiredChecks = []string{"ci"}
	preview, err := f.s.PreviewPublicationTransition(ctx, f.owner, in, false)
	if err != nil || preview.Allowed || !transitionHasBlock(preview, "project", p.ID) || !transitionHasBlock(preview, "task", f.task.ID) ||
		len(preview.Nodes) != 1 || !preview.Nodes[0].LocalCenter || !preview.Nodes[0].CurrentlyEligible || preview.Nodes[0].RequestedEligible {
		t.Fatal(preview, err)
	}
	if _, err = f.s.ConfirmPublicationTransition(ctx, f.owner, "forbidden-legacy-host", transitionConfirm(preview, in), false); err == nil {
		t.Fatal("silently lost local Center eligibility")
	}
	if _, err = f.s.ConfigurePublication(ctx, f.owner, "legacy-mode", domain.PublicationRequest{ExpectedVersion: p.Version, Policy: in.Policy}); err == nil {
		t.Fatal("legacy bypassed host preview")
	}
	in.Policy.DeliveryMode = "node_center_merge"
	preview, err = f.s.PreviewPublicationTransition(ctx, f.owner, in, true)
	if err != nil || !preview.Allowed || !preview.Nodes[0].RequestedEligible || preview.Tasks[0].RequestedPublisher != "center_pr" {
		t.Fatal(preview, err)
	}
	// Exact adapter result must remain bound: cannot replay a green preview
	// if the center adapter is now missing.
	if _, err = f.s.ConfirmPublicationTransition(ctx, f.owner, "missing-now", transitionConfirm(preview, in), false); err == nil {
		t.Fatal("stale adapter accepted")
	}
	if _, err = f.s.ConfirmPublicationTransition(ctx, f.owner, "compatible-mode", transitionConfirm(preview, in), true); err != nil {
		t.Fatal(err)
	}
	if got := f.snapshot(t); got.Project.Publication.DeliveryMode != "node_center_merge" || got.Project.PolicyVersion != s.Project.PolicyVersion || !got.PublicationTransitionSupported {
		t.Fatal(got.Project)
	}
}
func TestPublicationReviewOnlyRejectsGitHubChecks(t *testing.T) {
	p := domain.Project{Publication: &domain.PublicationPolicy{Mode: "review_only", DeliveryMode: "center", RequiredChecks: []string{"ci"}}}
	var problem *domain.Error
	if err := domain.ValidatePublication(p); !errors.As(err, &problem) {
		t.Fatal("仅审查不可包含远端 CI")
	}
}
