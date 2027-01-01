package app

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/nodedelivery"
	"coordica/internal/store"
)

// Existing hosted fixture rewrites only the synthetic HTTPS address to an
// isolated bare repo; no real API, remote credentials or live push are used.
func directCandidateMigrationFixture(t *testing.T) (*itFixture, *testPullHost, domain.PublicationPolicy) {
	t.Helper()
	ctx := context.Background()
	f, h := nodeDeliveryFixtureWithMode(t, nil, nil, "node_center_merge")
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		p.Publication = &domain.PublicationPolicy{Mode: "git"}
		return tx.Put("project", p.ID, p)
	}); err != nil {
		t.Fatal(err)
	}
	// Prove existing candidate has real review+checks and an old Owner approval.
	f.reviewAndValidate(t)
	c := f.candidate(t)
	if c.State != "ready_to_land" {
		t.Fatal(c.State)
	}
	raw, err := f.s.ApproveCandidate(ctx, f.owner, "old-approval", c.ID, domain.VersionRequest{ExpectedVersion: c.Version})
	_ = itDecode[domain.Candidate](t, raw, err)
	if err = f.s.ReportNodePresence(ctx, f.node, domain.ClaimRequest{NodeDeliveryRepository: "owner/repo", NodeCenterMergeVersion: domain.NodeCenterMergeVersion, Capabilities: recoveryCapabilities("codex")}); err != nil {
		t.Fatal(err)
	}
	return f, h, domain.PublicationPolicy{Mode: "github", DeliveryMode: "node_center_merge", RequiredChecks: []string{"ci"}}
}
func migrateCandidateFixture(t *testing.T, f *itFixture, policy domain.PublicationPolicy) domain.CandidateDeliveryMigrationReceipt {
	t.Helper()
	ctx := context.Background()
	c := f.candidate(t)
	p, err := f.w.PreviewCandidateDeliveryMigration(ctx, f.owner, c.ID, domain.CandidateDeliveryMigrationPreviewRequest{Policy: policy})
	if err != nil || !p.CanMigrate {
		t.Fatalf("preview=%+v err=%v", p, err)
	}
	in := domain.CandidateDeliveryMigrationRequest{ExpectedDigest: p.Digest, Policy: policy, Reason: "Owner confirms original candidate PR", Action: "migrate"}
	raw, err := f.w.MigrateCandidateDelivery(ctx, f.owner, "migrate", c.ID, in)
	out := itDecode[domain.CandidateDeliveryMigrationReceipt](t, raw, err)
	raw, err = f.w.MigrateCandidateDelivery(ctx, f.owner, "migrate", c.ID, in)
	again := itDecode[domain.CandidateDeliveryMigrationReceipt](t, raw, err)
	if !reflect.DeepEqual(out, again) || out.Commit != c.Commit || out.SourceRunID != c.SourceRunID || out.NodeID != f.node.NodeID || out.MaterializedDigest == "" {
		t.Fatal(out, again)
	}
	if _, err = f.w.MigrateCandidateDelivery(ctx, f.owner, "different-key", c.ID, in); err == nil {
		t.Fatal("duplicate migration accepted")
	}
	return out
}
func TestCandidateDeliveryMigrationOriginalNodePRNoMerge(t *testing.T) {
	ctx := context.Background()
	f, h, policy := directCandidateMigrationFixture(t)
	before := f.candidate(t)
	m := migrateCandidateFixture(t, f, policy)
	after := f.candidate(t)
	if after.Commit != before.Commit || after.Head != before.Head || after.Main != before.Main || after.SourceRunID != before.SourceRunID || after.Review != nil || after.ApprovedCommit != "" || after.DeliveryMigration == nil || !after.DeliveryMigration.RequiresPublicationApproval {
		t.Fatal(after)
	}
	p, err := f.s.Project(ctx)
	if err != nil || domain.GitHubPublication(p) {
		t.Fatal("project route changed", p, err)
	}
	if err = f.w.Tick(ctx); err != nil || h.ensures != 0 || h.merges != 0 {
		t.Fatal("Center wrote before node", err)
	}
	local, g := localDelivery(t, f, h)
	if g.Spec.Head != m.Commit || g.NodeID != m.NodeID || !g.CenterFinalMerge {
		t.Fatal(g)
	}
	// Issuing the grant is already enough to disallow rollback; local test,
	// branch/PR effects and acknowledgements may continue across restart.
	preview, err := f.w.PreviewCandidateDeliveryMigration(ctx, f.owner, before.ID, domain.CandidateDeliveryMigrationPreviewRequest{Policy: policy})
	if err != nil || preview.CanRollback {
		t.Fatal(preview, err)
	}
	f.w = &Integrator{Service: f.s, Git: f.w.Git, PullRequests: h}
	again, err := f.s.NextNodeDelivery(ctx, f.node)
	if err != nil || again == nil || again.DeliveryID != g.DeliveryID {
		t.Fatal(again, err)
	}
	for _, want := range []string{"branch_pending", "pr_pending", "review_wait"} {
		receipt, e := local.Advance(ctx, *g)
		if e != nil || receipt.Stage != want {
			t.Fatal(receipt, e)
		}
		if e = f.s.ReceiveNodeDelivery(ctx, f.node, receipt); e != nil {
			t.Fatal(e)
		}
		if e = f.s.ReceiveNodeDelivery(ctx, f.node, receipt); e != nil {
			t.Fatal(e)
		}
		if e = nodedelivery.Acknowledge(local.DataDir, receipt); e != nil {
			t.Fatal(e)
		}
	}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if c := f.candidate(t); c.PullRequest == nil || c.PullRequest.Number != 7 || c.PullRequest.MergeReady {
		t.Fatal(c)
	}
	req := domain.ClaimRequest{AssignmentContextVersion: domain.AssignmentContextVersion, ReviewContractVersion: domain.ReviewContractVersion, Capabilities: recoveryCapabilities("claude")}
	raw, err := f.s.Claim(ctx, f.node, "self-review", req, string(f.b))
	if err != nil || string(raw) != "null" {
		t.Fatal("author reviewed own candidate", string(raw), err)
	}
	raw, err = f.s.CreatePairing(ctx, f.owner, "peer", "Peer")
	pair := itDecode[map[string]string](t, raw, err)
	reg, err := f.s.Register(ctx, domain.RegisterRequest{Code: pair["code"], Name: "Peer", Platform: "test", Capacity: 1})
	if err != nil {
		t.Fatal(err)
	}
	peer, err := f.s.Authenticate(ctx, reg.Token)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = f.s.Claim(ctx, peer, "peer-review", req, string(f.b))
	review := itDecode[*domain.Assignment](t, raw, err)
	if review == nil || review.Run.Kind != "review" || review.Run.Base != m.Commit {
		t.Fatal(review)
	}
	_, err = f.s.Complete(ctx, peer, "finish-peer", review.Run.ID, domain.CompleteRequest{Generation: review.Run.Generation, Status: "succeeded", Quiescent: true, SessionID: "peer", Review: testReview(*review, domain.Review{Candidate: m.Commit, Verdict: "approve", Summary: "new independent review", Findings: []string{}})})
	if err != nil {
		t.Fatal(err)
	}
	h.ci = "success"
	for range 3 {
		if err = f.w.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	c := f.candidate(t)
	if c.State != "review_only" || c.Review == nil || c.Review.RunID == before.Review.RunID || c.ApprovedCommit != "" || h.ensures != 1 || h.creates != 1 || h.merges != 0 || h.statuses != 0 {
		t.Fatal(c, h)
	}
	if _, err = f.s.ApproveCandidate(ctx, f.owner, "attempt-approve", c.ID, domain.VersionRequest{ExpectedVersion: c.Version}); err == nil {
		t.Fatal("old candidate approval authorized merge")
	}
	if err = f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: *g, Action: "merge"}); err == nil {
		t.Fatal("node merge authorized")
	}
	actual, err := f.g.Query(ctx, f.remote, "refs/heads/main")
	if err != nil || actual != f.b {
		t.Fatal("main changed", actual, err)
	}
	// Simulate the owner taking action outside Coordica in this temporary bare
	// repository. Even exact candidate ancestry and an observed merged PR may
	// not be represented as a Center-authorized final publication without a
	// fresh durable intent. No real GitHub operation is performed.
	if _, err = f.g.Publish(ctx, f.w.repo(), f.remote, "refs/heads/main", gitops.OID(c.Main), gitops.OID(c.Commit)); err != nil {
		t.Fatal(err)
	}
	h.merged = true
	now := f.s.Now().Add(time.Minute)
	f.s.Now = func() time.Time { return now }
	f.w = &Integrator{Service: f.s, Git: f.w.Git, PullRequests: h}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	observed := f.candidate(t)
	if observed.State != "review_only" || observed.Commit != m.Commit || observed.ApprovedCommit != "" || h.merges != 0 || h.statuses != 0 || observed.PullRequest == nil || observed.PullRequest.MergeReady || !strings.Contains(observed.PullRequest.SyncError, "不能自动确认为已集成") {
		t.Fatalf("external action treated as authorized merge: %+v", observed)
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		intents, err := store.List[domain.Intent](tx, "intent")
		if err != nil {
			return err
		}
		if len(intents) != 0 {
			t.Fatalf("external merge created publication intent: %+v", intents)
		}
		var task domain.Task
		if err = tx.Get("task", observed.TaskID, &task); err != nil {
			return err
		}
		if task.State == "integrated" {
			t.Fatal("external merge marked task integrated")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
func TestCandidateDeliveryMigrationRollbackAndStalePreview(t *testing.T) {
	ctx := context.Background()
	f, h, policy := directCandidateMigrationFixture(t)
	c := f.candidate(t)
	preview, err := f.w.PreviewCandidateDeliveryMigration(ctx, f.owner, c.ID, domain.CandidateDeliveryMigrationPreviewRequest{Policy: policy})
	if err != nil || !preview.CanMigrate {
		t.Fatal(preview, err)
	}
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var fresh domain.Candidate
		if err := tx.Get("candidate", c.ID, &fresh); err != nil {
			return err
		}
		fresh.Version++
		return tx.Put("candidate", fresh.ID, fresh)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.w.MigrateCandidateDelivery(ctx, f.owner, "stale", c.ID, domain.CandidateDeliveryMigrationRequest{ExpectedDigest: preview.Digest, Policy: policy, Reason: "old", Action: "migrate"}); err == nil {
		t.Fatal("stale preview accepted")
	}
	m := migrateCandidateFixture(t, f, policy)
	preview, err = f.w.PreviewCandidateDeliveryMigration(ctx, f.owner, c.ID, domain.CandidateDeliveryMigrationPreviewRequest{Policy: policy})
	if err != nil || !preview.CanRollback {
		t.Fatal(preview, err)
	}
	raw, err := f.w.MigrateCandidateDelivery(ctx, f.owner, "rollback", c.ID, domain.CandidateDeliveryMigrationRequest{ExpectedDigest: preview.Digest, Policy: policy, Reason: "withdraw before local grant", Action: "rollback"})
	receipt := itDecode[domain.CandidateDeliveryMigrationReceipt](t, raw, err)
	if receipt.State != "rolled_back" || receipt.MigrationVersion != m.MigrationVersion+1 || receipt.Commit != m.Commit {
		t.Fatal(receipt)
	}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if grant, err := f.s.NextNodeDelivery(ctx, f.node); err != nil || grant != nil {
		t.Fatal(grant, err)
	}
	c = f.candidate(t)
	if c.State != "review_only" || c.Commit != m.Commit || c.ApprovedCommit != "" || h.creates != 0 || h.merges != 0 {
		t.Fatal(c)
	}
}

func TestCandidateDeliveryMigrationDriftNeverFallsBack(t *testing.T) {
	ctx := context.Background()
	f, h, policy := directCandidateMigrationFixture(t)
	m := migrateCandidateFixture(t, f, policy)
	g, err := f.s.NextNodeDelivery(ctx, f.node)
	if err != nil || g == nil {
		t.Fatal(g, err)
	}
	// A source stop/identity drift cannot be accepted merely because the original
	// candidate SHA and publication grant still look identical.
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var r domain.Run
		if err := tx.Get("run", m.SourceRunID, &r); err != nil {
			return err
		}
		r.Quiescent = false
		return tx.Put("run", r.ID, r)
	}); err != nil {
		t.Fatal(err)
	}
	if err = f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: *g, Action: "test"}); err == nil {
		t.Fatal("stale source grant retained")
	}
	if next, err := f.s.NextNodeDelivery(ctx, f.node); err != nil || next != nil {
		t.Fatal(next, err)
	}
	if err = f.w.Tick(ctx); err != nil || h.ensures != 0 || h.statuses != 0 || h.merges != 0 {
		t.Fatal("stale grant fell back to Center writer", err)
	}
	c := f.candidate(t)
	if c.Commit != m.Commit {
		t.Fatal("stale migration erased candidate", c)
	}
}

func TestCandidateDeliveryMigrationDirectUnknownWriteBarrier(t *testing.T) {
	ctx := context.Background()
	f, h, policy := directCandidateMigrationFixture(t)
	m := migrateCandidateFixture(t, f, policy)
	local, g := localDelivery(t, f, h)
	r, err := local.Advance(ctx, *g)
	if err != nil || r.Stage != "branch_pending" {
		t.Fatal(r, err)
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, r); err != nil {
		t.Fatal(err)
	}
	if err = nodedelivery.Acknowledge(local.DataDir, r); err != nil {
		t.Fatal(err)
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		pending, err := migratedRemotePhasePending(tx)
		if err == nil && !pending {
			t.Fatal("direct reservation not fenced during potential member write")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Restore synthetic unrelated direct intent with a known retry delay, as
	// after a lost response. It may be from an older Center before mutual fence.
	other := domain.Candidate{ID: "other-unknown-candidate", TaskID: "other-direct-task", Version: 1, Commit: string(f.b), State: "reconciling"}
	in := domain.Intent{ID: "other-unknown-intent", CandidateID: other.ID, Expected: string(f.b), Desired: string(f.b), State: "unknown", CreatedAt: f.s.Now()}
	other.IntegrationHold = &domain.IntegrationHold{CandidateID: other.ID, CandidateVersion: other.Version, Commit: other.Commit, IntentID: in.ID, Stage: "remote_write_unknown", RetryAt: f.s.Now().Add(time.Hour)}
	set := func(state string) {
		t.Helper()
		if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
			in.State = state
			if err := tx.Put("task", other.TaskID, domain.Task{ID: other.TaskID, State: "draft"}); err != nil {
				return err
			}
			if err := tx.Put("candidate", other.ID, other); err != nil {
				return err
			}
			return tx.Put("intent", in.ID, in)
		}); err != nil {
			t.Fatal(err)
		}
	}
	set("unknown")
	if err = f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: *g, Action: "branch"}); err == nil {
		t.Fatal("new branch write authorized during unknown direct intent")
	}
	if next, err := f.s.NextNodeDelivery(ctx, f.node); err != nil || next != nil {
		t.Fatal(next, err)
	}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if h.reads != 0 || h.ensures != 0 {
		t.Fatal("remote PR activity behind unknown direct intent")
	}
	// Idempotent existing evidence settlement is never turned into a grant.
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, r); err != nil {
		t.Fatal("old receipt cannot settle", err)
	}
	set("completed")
	for _, want := range []string{"pr_pending", "review_wait"} {
		r, err = local.Advance(ctx, *g)
		if err != nil || r.Stage != want {
			t.Fatal(r, err)
		}
		if err = f.s.ReceiveNodeDelivery(ctx, f.node, r); err != nil {
			t.Fatal(err)
		}
		if err = nodedelivery.Acknowledge(local.DataDir, r); err != nil {
			t.Fatal(err)
		}
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		pending, err := migratedRemotePhasePending(tx)
		if err == nil && pending {
			t.Fatal("stopped member PR still blocks independent direct writes")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	reads := h.reads
	set("unknown")
	if err = f.w.Tick(ctx); err != nil || h.reads != reads {
		t.Fatal("read-only PR sync escaped unknown direct fence", err)
	}
	set("completed")
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	c := f.candidateForTask(t, m.TaskID)
	if h.reads <= reads || h.creates != 1 || h.merges != 0 || c.PullRequest == nil || c.PullRequest.Head != m.Commit {
		t.Fatal("original PR observation did not recover", h, c)
	}
}

func TestOrdinaryRepairedCandidateDeliveryMigrationAndUpdateReadiness(t *testing.T) {
	ctx := context.Background()
	f, h := nodeDeliveryFixtureWithMode(t, nil, nil, "node_center_merge")
	// Same synthetic hosted fixture as other migration tests. No real push.
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		p.Publication = &domain.PublicationPolicy{Mode: "git"}
		return tx.Put("project", p.ID, p)
	}); err != nil {
		t.Fatal(err)
	}
	old := f.candidate(t)
	review := f.claim(t, "review")
	if _, err := f.s.Complete(ctx, f.node, "ordinary-rejected-review", review.Run.ID, domain.CompleteRequest{
		Generation: review.Run.Generation, Status: "succeeded", Quiescent: true,
		Review: testReview(review, domain.Review{Candidate: old.Commit, Verdict: "changes_requested", Summary: "Repair actual fixture behavior", Findings: []string{"Fix source behavior"}}),
	}); err != nil {
		t.Fatal(err)
	}
	repair := f.claim(t, "implement")
	if repair.Run.CandidateID != old.ID || repair.Run.Base != old.Commit {
		t.Fatal(repair.Run)
	}
	head, ar := deliveryFixtureArtifact(t, f, repair, "feature.txt")
	raw, err := f.s.Complete(ctx, f.node, "ordinary-repair-result", repair.Run.ID, domain.CompleteRequest{
		Generation: repair.Run.Generation, Status: "succeeded", Quiescent: true, Head: string(head), ArtifactID: ar.ID,
	})
	source := itDecode[domain.Run](t, raw, err)
	for range 2 {
		if err = f.w.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	current := func() domain.Candidate {
		t.Helper()
		var c domain.Candidate
		if e := f.s.DB.View(ctx, func(tx *store.Tx) error {
			var task domain.Task
			if e := tx.Get("task", old.TaskID, &task); e != nil {
				return e
			}
			return tx.Get("candidate", task.CurrentCandidateID, &c)
		}); e != nil {
			t.Fatal(e)
		}
		return c
	}
	c := current()
	freshReview := f.claim(t, "review")
	if _, err = f.s.Complete(ctx, f.node, "ordinary-approved-review", freshReview.Run.ID, domain.CompleteRequest{Generation: freshReview.Run.Generation, Status: "succeeded", Quiescent: true, Review: testReview(freshReview, domain.Review{Candidate: c.Commit, Verdict: "approve", Summary: "Verified repaired behavior", Findings: []string{}})}); err != nil {
		t.Fatal(err)
	}
	c = current()
	if len(f.snapshot(t).Candidates) != 2 {
		t.Fatal("lost prior candidate")
	}
	if c.Base != old.Main || c.Base == source.Base || c.State != "ready_to_land" || c.SourceRunID != source.ID {
		t.Fatal(c, source)
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		if !candidateSourceBaseMatches(tx, source, c) {
			t.Fatal("genuine ordinary repair rejected")
		}
		bad := source
		bad.CandidateID = "unknown"
		if candidateSourceBaseMatches(tx, bad, c) {
			t.Fatal("arbitrary repair ancestry accepted")
		}
		bad = source
		bad.AuthorizationVersion++
		if candidateSourceBaseMatches(tx, bad, c) {
			t.Fatal("wrong authority accepted")
		}
		bad = source
		bad.NodeID = "arbitrary-node"
		if candidateSourceBaseMatches(tx, bad, c) {
			t.Fatal("wrong source node accepted")
		}
		bad = source
		bad.Generation = review.Run.Generation
		if candidateSourceBaseMatches(tx, bad, c) {
			t.Fatal("noncausal repair accepted")
		}
		badC := c
		badC.Base = old.Head
		if candidateSourceBaseMatches(tx, source, badC) {
			t.Fatal("wrong cumulative base accepted")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// P117 exact paused maintenance verifies the repaired candidate and
	// independently checks source artifact, check witness and review receipt.
	project, err := f.s.Project(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.ProjectAction(ctx, f.owner, "pause-repaired-update", "pause", domain.VersionRequest{ExpectedVersion: project.Version}); err != nil {
		t.Fatal(err)
	}
	if ready := f.s.UpdateReadiness(ctx, "activation", true, true); !ready.Ready {
		t.Fatalf("stationary repaired candidate rejected: %+v", ready)
	}
	// Exact prior repair evidence is also fenced; a new version of the
	// historical candidate cannot reuse the preceding material verification.
	changed := false
	changedReady := f.s.updateReadinessWithVerifier(ctx, "activation", true, true, func(checkCtx context.Context, m updateMaterialCheck, verify bool) bool {
		if !changed {
			changed = true
			if e := f.s.DB.Update(checkCtx, func(tx *store.Tx) error {
				var prior domain.Candidate
				if err := tx.Get("candidate", old.ID, &prior); err != nil {
					return err
				}
				prior.Version++
				return tx.Put("candidate", prior.ID, prior)
			}); e != nil {
				t.Fatal(e)
			}
		}
		return f.s.verifyUpdateMaterial(checkCtx, m, verify)
	})
	if !changed || changedReady.Ready || len(changedReady.Blockers) == 0 || changedReady.Blockers[0].Code != "readiness_changed" {
		t.Fatal("old repair provenance reused after version changed", changedReady)
	}
	if ready := f.s.UpdateReadiness(ctx, "activation", true, true); !ready.Ready {
		t.Fatal("fresh same authority repair verification failed", ready)
	}

	project, err = f.s.Project(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.ProjectAction(ctx, f.owner, "resume-repaired-update", "resume", domain.VersionRequest{ExpectedVersion: project.Version}); err != nil {
		t.Fatal(err)
	}
	if err = f.s.ReportNodePresence(ctx, f.node, domain.ClaimRequest{NodeDeliveryRepository: "owner/repo", NodeCenterMergeVersion: domain.NodeCenterMergeVersion, Capabilities: recoveryCapabilities("codex")}); err != nil {
		t.Fatal(err)
	}
	policy := domain.PublicationPolicy{Mode: "github", DeliveryMode: "node_center_merge", RequiredChecks: []string{"ci"}}
	preview, e := f.w.PreviewCandidateDeliveryMigration(ctx, f.owner, c.ID, domain.CandidateDeliveryMigrationPreviewRequest{Policy: policy})
	if e != nil || !preview.CanMigrate {
		t.Fatal(preview, e)
	}
	raw, err = f.w.MigrateCandidateDelivery(ctx, f.owner, "migrate-repaired", c.ID, domain.CandidateDeliveryMigrationRequest{ExpectedDigest: preview.Digest, Policy: policy, Reason: "Owner confirms repaired original node PR", Action: "migrate"})
	m := itDecode[domain.CandidateDeliveryMigrationReceipt](t, raw, err)
	if m.Commit != c.Commit || m.NodeID != source.NodeID {
		t.Fatal(m)
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		var current domain.Candidate
		if e = tx.Get("candidate", c.ID, &current); e != nil {
			return e
		}
		effective, e := effectiveCandidatePublication(tx, p, current)
		if e != nil {
			return e
		}
		if !domain.NodeCenterFinalMerge(effective) {
			t.Fatal("valid repaired migration incorrectly fell back", effective.Publication)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if h.merges != 0 || h.creates != 0 {
		t.Fatal("migration performed remote write itself", h)
	}
}
