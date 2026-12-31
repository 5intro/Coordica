package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/nodedelivery"
	"coordica/internal/store"
)

func TestRejectedPRObservationDrainsBeforeRepair(t *testing.T) {
	ctx := context.Background()
	f, h := nodeDeliveryFixture(t)
	local, g := localDelivery(t, f, h)
	for _, stage := range []string{"branch_pending", "pr_pending", "review_wait"} {
		r, err := local.Advance(ctx, *g)
		if err != nil || r.Stage != stage {
			t.Fatalf("delivery stage %s: %+v %v", stage, r, err)
		}
		if err = f.s.ReceiveNodeDelivery(ctx, f.node, r); err != nil {
			t.Fatal(err)
		}
		if err = nodedelivery.Acknowledge(local.DataDir, r); err != nil {
			t.Fatal(err)
		}
	}
	// Node read began while original authority was valid; no merge attempted.
	h.ci = "failure"
	r, err := local.Advance(ctx, *g)
	if !errors.Is(err, domain.ErrPublicationNotReady) || r.Stage != "review_wait" {
		t.Fatalf("expected pending read, got %+v %v", r, err)
	}
	pending, err := nodedelivery.PreparedReceipt(local.DataDir, *g, "remote_check_pending")
	if err != nil || pending == nil {
		t.Fatal("missing local durable observation", err)
	}
	refreshHosted(t, f)
	after := f.candidate(t)
	if after.State != "rejected" {
		t.Fatalf("Center did not reject the original PR: %+v", after)
	}
	task := f.snapshot(t).Tasks[0]
	if task.State != "ready" || task.CurrentCandidateID != "" {
		t.Fatalf("repair not queued: %+v", task)
	}
	var original nodeDeliveryBinding
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("node_delivery", g.TaskID, &original) }); err != nil {
		t.Fatal(err)
	}
	// Cross-actor and altered identity/evidence cannot acknowledge the journal.
	wrong := *pending
	wrongPR := *pending.PullRequest
	wrong.PullRequest = &wrongPR
	wrongPR.Number++
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, wrong); err == nil {
		t.Fatal("wrong PR accepted")
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.owner, *pending); err == nil {
		t.Fatal("wrong actor accepted")
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, *pending); err != nil {
		t.Fatal("historical observation rejected", err)
	}
	var first rejectedDeliveryObservation
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("node_delivery_rejected_observation", g.DeliveryID, &first) }); err != nil {
		t.Fatal(err)
	}
	// Lose the response; exact replay must perform no state write.
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, *pending); err != nil {
		t.Fatal("lost acknowledgement replay failed", err)
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		var current nodeDeliveryBinding
		if err := tx.Get("node_delivery", g.TaskID, &current); err != nil {
			return err
		}
		if !reflect.DeepEqual(current, original) {
			t.Fatal("active historical binding changed")
		}
		var saved rejectedDeliveryObservation
		if err := tx.Get("node_delivery_rejected_observation", g.DeliveryID, &saved); err != nil {
			return err
		}
		if !reflect.DeepEqual(saved, first) {
			t.Fatal("quarantine replay rewrote record")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.candidate(t), after) || !reflect.DeepEqual(f.snapshot(t).Tasks[0], task) {
		t.Fatal("receipt changed rejected candidate or repair")
	}
	if err = f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: *g, Action: "merge"}); err == nil {
		t.Fatal("rejected grant regained merge authority")
	}
	if err = nodedelivery.Acknowledge(local.DataDir, *pending); err != nil {
		t.Fatal(err)
	}
	if left, err := nodedelivery.PendingReceipts(local.DataDir, true); err != nil || len(left) != 0 {
		t.Fatal("journal still blocks work", err)
	}
	next := f.claim(t, "implement")
	if next.Run.ID == g.RunID || next.Run.NodeID != g.NodeID || next.Run.Generation <= g.Generation || h.merges != 0 {
		t.Fatal("incorrect repair claim or remote publication")
	}
}

// A Center may already have authorized a successor while an older durable local
// journal survives (for example the sender was not the active process during
// repair). The archived binding, not the new live PR grant, witnesses the old
// exact pending observation.
func TestArchivedRejectedPRObservationDrainsAfterSuccessorGrant(t *testing.T) {
	ctx := context.Background()
	f, h := nodeDeliveryFixture(t)
	local, g := localDelivery(t, f, h)
	for _, stage := range []string{"branch_pending", "pr_pending", "review_wait"} {
		r, err := local.Advance(ctx, *g)
		if err != nil || r.Stage != stage {
			t.Fatalf("stage %s: %v", stage, err)
		}
		if err = f.s.ReceiveNodeDelivery(ctx, f.node, r); err != nil {
			t.Fatal(err)
		}
		if err = nodedelivery.Acknowledge(local.DataDir, r); err != nil {
			t.Fatal(err)
		}
	}
	h.ci = "failure"
	if _, err := local.Advance(ctx, *g); !errors.Is(err, domain.ErrPublicationNotReady) {
		t.Fatal(err)
	}
	pending, err := nodedelivery.PreparedReceipt(local.DataDir, *g, "remote_check_pending")
	if err != nil || pending == nil {
		t.Fatal("missing pending", err)
	}
	refreshHosted(t, f)
	if f.candidate(t).State != "rejected" {
		t.Fatal("original PR not independently rejected")
	}
	// Advance actual service-side repair; never invoke a harness or remote Git.
	repair := f.claim(t, "implement")
	bundle, err := f.w.InputBundle(ctx, repair.Run)
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "repair")
	if err = f.g.CloneSnapshot(ctx, bundle, gitops.OID(repair.Run.Base), work); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(work, "src", "feature.txt"), []byte("repaired fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	head, err := f.g.CommitAll(ctx, work, "repair fixture", gitops.Identity{})
	if err != nil {
		t.Fatal(err)
	}
	materialPath := filepath.Join(t.TempDir(), "repair.bundle")
	if _, err = f.g.CreateBundle(ctx, work, gitops.OID(repair.Run.Base), head, materialPath); err != nil {
		t.Fatal(err)
	}
	material, err := os.Open(materialPath)
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := f.s.UploadArtifact(ctx, f.node, repair.Run.ID, material)
	material.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.Complete(ctx, f.node, ID("complete_"), repair.Run.ID, domain.CompleteRequest{Generation: repair.Run.Generation, Status: "succeeded", Head: string(head), ArtifactID: artifact.ID, SessionID: "repair-session", Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	h.ci = "pending"
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	successor, err := f.s.NextNodeDelivery(ctx, f.node)
	if err != nil {
		t.Fatal(err)
	}
	if successor == nil {
		if err = f.w.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		successor, err = f.s.NextNodeDelivery(ctx, f.node)
	}
	if err != nil || successor == nil || successor.DeliveryID == g.DeliveryID || successor.Generation <= g.Generation {
		t.Fatal("successor grant missing", err)
	}
	var before nodeDeliveryBinding
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		var prior nodeDeliveryBinding
		if err := tx.Get("node_delivery_history", g.DeliveryID, &prior); err != nil {
			return err
		}
		if !reflect.DeepEqual(prior.Grant, *g) {
			t.Fatal("history grant changed")
		}
		return tx.Get("node_delivery", g.TaskID, &before)
	}); err != nil {
		t.Fatal(err)
	}
	wrong := *pending
	pr := *pending.PullRequest
	pr.Number++
	wrong.PullRequest = &pr
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, wrong); err == nil {
		t.Fatal("wrong archived PR accepted")
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.owner, *pending); err == nil {
		t.Fatal("wrong actor accepted")
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, *pending); err != nil {
		t.Fatal("archived observation rejected", err)
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, *pending); err != nil {
		t.Fatal("archived lost ACK replay rejected", err)
	}
	if err = nodedelivery.Acknowledge(local.DataDir, *pending); err != nil {
		t.Fatal(err)
	}
	if left, err := nodedelivery.PendingReceipts(local.DataDir, true); err != nil || len(left) != 0 {
		t.Fatal("original journal still gates admission", err)
	}
	if err = f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: *g, Action: "inspect"}); err == nil {
		t.Fatal("old inspect authority restored")
	}
	if err = f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: *successor, Action: "test"}); err != nil {
		t.Fatal("new grant authority lost", err)
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		var after nodeDeliveryBinding
		if err := tx.Get("node_delivery", g.TaskID, &after); err != nil {
			return err
		}
		if !reflect.DeepEqual(after, before) {
			t.Fatal("successor changed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if h.merges != 0 {
		t.Fatal("unexpected merge")
	}
}
