package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/nodedelivery"
	"coordica/internal/store"
)

// Add an independent, non-overlapping task using the same Center and bare
// repository. Its paired runner intentionally shares the first node's name.
func secondDeliveryTask(t *testing.T, f *itFixture, other Actor) string {
	t.Helper()
	ctx := context.Background()
	raw, err := f.s.CreateWorkShare(ctx, f.owner, "second-share", domain.WorkShareCreateRequest{Title: "second", NodeID: other.NodeID})
	share := itDecode[domain.WorkShare](t, raw, err)
	raw, err = f.s.CreateTask(ctx, f.owner, "second-task", domain.Task{Title: "Other file", Description: "Add another file", Acceptance: "File exists",
		AllowedPaths: []string{"other.txt"}, WorkShareID: share.ID, Tool: "codex", BudgetSeconds: 14400, MaxRunSeconds: 3600})
	task := itDecode[domain.Task](t, raw, err)
	if _, err = f.s.TaskAction(ctx, f.owner, "approve-second", task.ID, "approve", domain.VersionRequest{ExpectedVersion: task.Version}); err != nil {
		t.Fatal(err)
	}
	second := *f
	second.node = other
	run := second.claim(t, "implement").Run
	work := filepath.Join(t.TempDir(), "other")
	if err = f.g.Clone(ctx, f.remote, work); err != nil {
		t.Fatal(err)
	}
	if err = f.g.Checkout(ctx, work, f.b); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(work, "other.txt"), []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	head, err := f.g.CommitAll(ctx, work, "other task", gitops.Identity{})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "other.bundle")
	if _, err = f.g.CreateBundle(ctx, work, f.b, head, path); err != nil {
		t.Fatal(err)
	}
	bundle, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer bundle.Close()
	artifact, err := f.s.UploadArtifact(ctx, other, run.ID, bundle)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.s.Complete(ctx, other, "complete-second", run.ID, domain.CompleteRequest{Generation: run.Generation, Status: "succeeded",
		Head: string(head), ArtifactID: artifact.ID, SessionID: "other-session", Quiescent: true})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = f.w.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	return task.ID
}

func TestNodeDeliveryConcurrentExclusiveGrants(t *testing.T) {
	ctx := context.Background()
	f, h := nodeDeliveryFixture(t)
	raw, err := f.s.CreatePairing(ctx, f.owner, "pair-other", "Local runner")
	pair := itDecode[map[string]string](t, raw, err)
	reg, err := f.s.Register(ctx, domain.RegisterRequest{Code: pair["code"], Name: "Local runner", Platform: "test", Capacity: 1})
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.s.Authenticate(ctx, reg.Token)
	if err != nil {
		t.Fatal(err)
	}
	presence := domain.ClaimRequest{NodeDeliveryRepository: "owner/repo"}
	if err = f.s.ReportNodePresence(ctx, other, presence); err != nil {
		t.Fatal(err)
	}
	if err = f.s.ReportNodePresence(ctx, f.node, domain.ClaimRequest{}); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []Actor{other, f.node} {
		if g, err := f.s.NextNodeDelivery(ctx, actor); err != nil || g != nil {
			t.Fatal("old runner or same-name substitute received grant", err)
		}
	}
	if c := f.candidate(t); c.NodeDelivery.WaitReason != "node_delivery_unavailable" || h.ensures != 0 {
		t.Fatal("missing capability did not remain waiting")
	}
	if err = f.s.ReportNodePresence(ctx, f.node, presence); err != nil {
		t.Fatal(err)
	}
	actors := []Actor{f.node, other}
	tasks := []string{f.candidate(t).TaskID, secondDeliveryTask(t, f, other)}
	// As in production, all paired nodes poll the same Center concurrently.
	var wg sync.WaitGroup
	var grants [8]*nodedelivery.Grant
	var errs [8]error
	for i := range grants {
		wg.Go(func() {
			grants[i], errs[i] = f.s.NextNodeDelivery(ctx, actors[i%2])
		})
	}
	wg.Wait()
	for i, g := range grants {
		if errs[i] != nil || g == nil {
			t.Fatalf("claim %d: grant=%v err=%v", i, g != nil, errs[i])
		}
		if g.DeliveryID == "" || g.DeliveryID != grants[i%2].DeliveryID || g.NodeID != actors[i%2].NodeID || g.TaskID != tasks[i%2] {
			t.Fatal("grant was replaced or shared")
		}
	}
	if grants[0].DeliveryID == grants[1].DeliveryID || grants[0].Spec.Head == grants[1].Spec.Head {
		t.Fatal("deliveries shared a grant or SHA")
	}
	op := NodeDeliveryOperation{Grant: *grants[0], Action: "test"}
	if err := f.s.AuthorizeNodeDelivery(ctx, other, op); err == nil {
		t.Fatal("other runner used grant")
	}
	if _, err := f.s.RevokeNode(ctx, f.owner, "revoke-node", f.node.NodeID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.AuthorizeNodeDelivery(ctx, f.node, op); err == nil {
		t.Fatal("revoked grant used")
	}
	if g, err := f.s.NextNodeDelivery(ctx, other); err != nil || g == nil || g.DeliveryID != grants[1].DeliveryID {
		t.Fatal("revoked work silently reassigned", err)
	}
}

func TestNodeDeliveryReceiptMustMatchCurrentCandidate(t *testing.T) {
	ctx := context.Background()
	f, h := nodeDeliveryFixture(t)
	w, g := localDelivery(t, f, h)
	r, err := w.Advance(ctx, *g)
	if err != nil {
		t.Fatal(err)
	}
	c := f.candidate(t)
	// Main moved, the same candidate ID was prepared again before the old receipt arrived.
	c.Commit = strings.Repeat("c", 40)
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("candidate", c.ID, c) }); err != nil {
		t.Fatal(err)
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, r); err == nil {
		t.Fatal("old fixed SHA was accepted on a rebuilt candidate")
	}
}

func nodeLanding(t *testing.T) (*itFixture, *testPullHost, nodedelivery.Worker, *nodedelivery.Grant) {
	t.Helper()
	ctx := context.Background()
	f, h := nodeDeliveryFixture(t)
	w, g := localDelivery(t, f, h)
	for _, stage := range []string{"branch_pending", "pr_pending", "review_wait"} {
		r, err := w.Advance(ctx, *g)
		if err != nil || r.Stage != stage {
			t.Fatalf("step %s: %s %v", stage, r.Stage, err)
		}
		if err = f.s.ReceiveNodeDelivery(ctx, f.node, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if h.reviewCheck != "pending" || f.candidate(t).Review != nil {
		t.Fatal("self-review granted independent review")
	}
	f.reviewAndValidate(t)
	h.ci = "success"
	refreshHosted(t, f)
	if f.candidate(t).State != "landing" || h.merges != 0 {
		t.Fatal("no exclusive landing intent")
	}
	return f, h, w, g
}

func TestNodeDeliveryReceiptAloneNeverResolvesMerge(t *testing.T) {
	ctx := context.Background()
	f, h, _, g := nodeLanding(t)
	var b nodeDeliveryBinding
	if err := f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("node_delivery", g.TaskID, &b) }); err != nil {
		t.Fatal(err)
	}
	r := *b.LastReceipt
	r.Stage = "merged"
	r.PullRequest.State = "merged"
	r.PullRequest.MergeCommit = g.Spec.Head
	if err := f.s.ReceiveNodeDelivery(ctx, f.node, r); err != nil {
		t.Fatal(err)
	}
	before := f.snapshot(t).Tasks[0].Retries
	if err := f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if c := f.candidate(t); c.State != "landing" || f.snapshot(t).Tasks[0].Retries != before || h.merges != 0 {
		t.Fatalf("unconfirmed receipt resolved live intent, state=%s", c.State)
	}
}

func TestNodeDeliveryLateReceiptAfterCenterRecovery(t *testing.T) {
	ctx := context.Background()
	f, h, w, g := nodeLanding(t)
	h.lostMerge = true
	r, err := w.Advance(ctx, *g)
	if err == nil || r.Stage != "merge_pending" {
		t.Fatal("expected lost merge response")
	}
	db, err := store.Open(filepath.Join(f.s.Dir, "coordica.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f.s = New(db, f.s.Dir)
	f.w = &Integrator{Service: f.s, Git: f.w.Git, PullRequests: h}
	if err = f.w.Tick(ctx); err != nil || f.candidate(t).State != "landed" || h.merges != 1 {
		t.Fatal("center failed independent recovery", err)
	}
	pending, err := nodedelivery.PendingReceipts(w.DataDir, true)
	if err != nil || len(pending) != 1 {
		t.Fatal("missing pending receipt", err)
	}
	before := f.candidate(t).Version
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, pending[0]); err != nil {
		t.Fatal("late receipt blocks runner", err)
	}
	if err = nodedelivery.Acknowledge(w.DataDir, pending[0]); err != nil {
		t.Fatal(err)
	}
	if after := f.candidate(t); after.Version != before || after.State != "landed" || h.merges != 1 {
		t.Fatal("late receipt changed terminal facts")
	}
}

type observedMergeHost struct {
	*testPullHost
	commit string
}

func (h observedMergeHost) Inspect(ctx context.Context, s domain.PullRequestSpec) (domain.PullRequestStatus, error) {
	f, err := h.testPullHost.Inspect(ctx, s)
	f.MergeCommit = h.commit
	return f, err
}

func TestNodeDeliveryCenterChecksActualMergeCommit(t *testing.T) {
	ctx := context.Background()
	f, h, w, g := nodeLanding(t)
	if _, err := w.Advance(ctx, *g); err != nil {
		t.Fatal(err)
	}
	// A revocation after the write prevents further node actions. The Center
	// still needs to determine whether the original operation took effect.
	if _, err := f.s.RevokeNode(ctx, f.owner, "revoke-inflight", f.node.NodeID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Advance(ctx, *g); err == nil || f.candidate(t).NodeDelivery.WaitReason != "revoked_node" {
		t.Fatal("revoked node retained authority")
	}
	// The target already contains the candidate. Create the separate PR
	// merge object locally, but withhold it from the remote target.
	merge, err := f.g.BuildCandidate(ctx, f.w.repo(), f.b, gitops.OID(g.Spec.Head), filepath.Join(t.TempDir(), "pr-merge"), gitops.Identity{})
	if err != nil {
		t.Fatal(err)
	}
	f.w.PullRequests = observedMergeHost{h, string(merge.Commit)}
	if err := f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if state := f.candidate(t).State; state != "landing" {
		t.Fatalf("mismatched merge commit accepted, state=%s", state)
	}
	if _, err = f.g.Publish(ctx, f.w.repo(), f.remote, "refs/heads/main", gitops.OID(g.Spec.Head), merge.Commit); err != nil {
		t.Fatal(err)
	}
	now := f.s.Now().Add(time.Minute)
	f.s.Now = func() time.Time { return now }
	if err := f.w.Tick(ctx); err != nil || f.candidate(t).State != "landed" || h.merges != 1 ||
		f.candidate(t).PullRequest.MergeCommit != string(merge.Commit) {
		t.Fatal("matching evidence did not recover", err)
	}
}

func TestNodeDeliveryRefreshCannotChangePRIdentity(t *testing.T) {
	ctx := context.Background()
	f, _, _, g := nodeLanding(t)
	var b nodeDeliveryBinding
	if err := f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("node_delivery", g.TaskID, &b) }); err != nil {
		t.Fatal(err)
	}
	r := *b.LastReceipt
	r.WaitReason = "remote_check_pending"
	r.PullRequest.Number++
	if err := f.s.ReceiveNodeDelivery(ctx, f.node, r); err == nil {
		t.Fatal("a different PR replaced the last receipt")
	}
}
