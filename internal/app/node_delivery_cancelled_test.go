package app

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/nodedelivery"
	"coordica/internal/store"
)

// The same on-disk Worker journal and Acknowledge sequence used by Runner
// flush: a cancelled task must not strand that host's next legitimate claim.
func TestCancelledNodeDeliveryQuarantinesOriginalPendingReceipt(t *testing.T) {
	ctx := context.Background()
	f, h := nodeDeliveryFixture(t)
	w, g := localDelivery(t, f, h)
	r, err := w.Advance(ctx, *g)
	if err != nil || r.Stage != "branch_pending" {
		t.Fatalf("durable receipt: %v %s", err, r.Stage)
	}
	pending, err := nodedelivery.PendingReceipts(w.DataDir, true)
	if err != nil || len(pending) != 1 || !reflect.DeepEqual(pending[0], r) {
		t.Fatal("pending original local receipt missing", err)
	}
	otherRaw, err := f.s.CreatePairing(ctx, f.owner, "other-cancel", "Local runner")
	pair := itDecode[map[string]string](t, otherRaw, err)
	reg, err := f.s.Register(ctx, domain.RegisterRequest{Code: pair["code"], Name: "Local runner", Platform: "test", Capacity: 1})
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.s.Authenticate(ctx, reg.Token)
	if err != nil {
		t.Fatal(err)
	}
	before := f.snapshot(t).Tasks[0]
	if _, err = f.s.TaskAction(ctx, f.owner, "cancel-delivery", before.ID, "cancel", domain.VersionRequest{ExpectedVersion: before.Version}); err != nil {
		t.Fatal(err)
	}
	cancelled := f.snapshot(t)
	// Scope/candidate identity and exact original node are mandatory.
	if err = f.s.ReceiveNodeDelivery(ctx, other, r); err == nil {
		t.Fatal("same-name foreign node accepted")
	}
	forged := r
	forged.Grant.DeliveryID += "changed"
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, forged); err == nil {
		t.Fatal("changed grant accepted")
	}
	forged = r
	forged.Stage = "pr_pending"
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, forged); err == nil {
		t.Fatal("impossible stage accepted")
	}
	forged = r
	proof := *r.Evidence
	proof.Head = strings.Repeat("c", 40)
	forged.Evidence = &proof
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, forged); err == nil {
		t.Fatal("changed evidence accepted")
	}
	var original nodeDeliveryBinding
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("node_delivery", g.TaskID, &original) }); err != nil {
		t.Fatal(err)
	}
	c := f.candidate(t)
	stale := c
	stale.Commit = strings.Repeat("b", 40)
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("candidate", c.ID, stale) }); err != nil {
		t.Fatal(err)
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, r); err == nil {
		t.Fatal("changed fixed candidate accepted")
	}
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("candidate", c.ID, c) }); err != nil {
		t.Fatal(err)
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, pending[0]); err != nil {
		t.Fatal("cancelled pending receipt permanently blocked", err)
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, pending[0]); err != nil {
		t.Fatal("identical ACK not repeatable", err)
	}
	// Durable quarantine, not state advancement or authorization.
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		var current nodeDeliveryBinding
		if err := tx.Get("node_delivery", g.TaskID, &current); err != nil {
			return err
		}
		if !reflect.DeepEqual(current, original) {
			t.Fatal("active binding changed")
		}
		quarantined, err := store.List[cancelledDeliveryReceipt](tx, "node_delivery_quarantine")
		if err != nil {
			return err
		}
		if len(quarantined) != 1 || !reflect.DeepEqual(quarantined[0].Receipt, r) {
			t.Fatal("missing exact durable quarantine")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	after := f.snapshot(t)
	if !reflect.DeepEqual(cancelled.Project, after.Project) || !reflect.DeepEqual(cancelled.Tasks, after.Tasks) || !reflect.DeepEqual(cancelled.Runs, after.Runs) || !reflect.DeepEqual(cancelled.Candidates, after.Candidates) {
		t.Fatal("quarantine changed live policy/candidate/run/task")
	}
	count := 0
	for _, event := range after.Events {
		if event.Kind == "node_delivery.receipt_quarantined" && event.ObjectID == g.CandidateID {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("audit count %d", count)
	}
	forged = r
	forged.WaitReason = "timeout"
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, forged); err == nil {
		t.Fatal("different second quarantine overwrote evidence")
	}
	for _, action := range []string{"test", "branch", "pr", "inspect", "merge"} {
		if err = f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: *g, Action: action}); err == nil {
			t.Fatalf("cancelled action %s authorized after quarantine", action)
		}
	}
	if _, err = f.w.NodeDeliveryBundle(ctx, f.node, *g); err == nil {
		t.Fatal("cancelled snapshot served")
	}
	if grant, err := f.s.NextNodeDelivery(ctx, f.node); err != nil || grant != nil {
		t.Fatal("old delivery redispatched", err)
	}
	if err = nodedelivery.Acknowledge(w.DataDir, pending[0]); err != nil {
		t.Fatal(err)
	}
	if pending, err = nodedelivery.PendingReceipts(w.DataDir, true); err != nil || len(pending) != 0 {
		t.Fatal("unsettled local journal remains", err)
	}
	raw, err := f.s.CreateTask(ctx, f.owner, "next-task", domain.Task{Title: "Other", Description: "Independent", Acceptance: "Check", AllowedPaths: []string{"other.txt"}, Tool: "codex", DevelopmentNodeID: f.node.NodeID, BudgetSeconds: 100, MaxRunSeconds: 60})
	next := itDecode[domain.Task](t, raw, err)
	if _, err = f.s.TaskAction(ctx, f.owner, "next-approve", next.ID, "approve", domain.VersionRequest{ExpectedVersion: next.Version}); err != nil {
		t.Fatal(err)
	}
	req := domain.ClaimRequest{NodeDeliveryRepository: "owner/repo", ProgressVersion: domain.ProgressVersion, Capabilities: []domain.Capability{{Tool: "codex", Available: true, Structured: true, Cancel: true, Review: true}}}
	raw, err = f.w.Claim(ctx, f.node, "fresh-claim", req)
	assignment := itDecode[*domain.Assignment](t, raw, err)
	if assignment == nil || assignment.Task.ID != next.ID || assignment.Run.NodeID != f.node.NodeID {
		t.Fatal("next independent task did not claim")
	}
	if h.ensures != 0 || h.merges != 0 {
		t.Fatal("quarantine caused a remote write")
	}
}
