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

func TestInvalidatedPRObservationDrainsAcrossMainMove(t *testing.T) {
	for _, archivedFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "before_successor", true: "after_successor"}[archivedFirst], func(t *testing.T) {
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
			old := f.candidate(t)
			other := filepath.Join(t.TempDir(), "main-move")
			if err := f.g.Clone(ctx, f.remote, other); err != nil {
				t.Fatal(err)
			}
			if err := f.g.Checkout(ctx, other, f.b); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(other, "src", "other.txt"), []byte("moved fixture main"), 0600); err != nil {
				t.Fatal(err)
			}
			head, err := f.g.CommitAll(ctx, other, "moved fixture main", gitops.Identity{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.g.Publish(ctx, other, f.remote, "refs/heads/main", f.b, head); err != nil {
				t.Fatal(err)
			}
			h.base = string(head)
			if _, err = local.Advance(ctx, *g); err == nil {
				t.Fatal("node accepted mismatched PR base")
			}
			pending, err := nodedelivery.PreparedReceipt(local.DataDir, *g, "branch_changed")
			if err != nil || pending == nil || pending.PullRequest.Base != g.Spec.Base {
				t.Fatal("missing old pending observation", err)
			}
			refreshHosted(t, f)
			invalid := f.candidate(t)
			if invalid.State != "accepted" || invalid.Commit != "" || invalid.Main != "" {
				t.Fatalf("Center did not invalidate original candidate: %+v", invalid)
			}
			var successor *nodedelivery.Grant
			rebuild := func() {
				t.Helper()
				for i := 0; i < 3; i++ {
					if err = f.w.Tick(ctx); err != nil {
						t.Fatal(err)
					}
				}
				current := f.candidate(t)
				if current.ID != old.ID || current.Commit == old.Commit || current.Main != string(head) {
					t.Fatal("not rebuilt under same ID", current)
				}
				successor, err = f.s.NextNodeDelivery(ctx, f.node)
				if err != nil || successor == nil || successor.DeliveryID == g.DeliveryID || successor.Spec.Head == g.Spec.Head {
					t.Fatal("missing rebuilt grant", err)
				}
			}
			if archivedFirst {
				rebuild()
			}
			current := f.candidate(t)
			var binding nodeDeliveryBinding
			if err = f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("node_delivery", g.TaskID, &binding) }); err != nil {
				t.Fatal(err)
			}
			wrong := *pending
			pr := *pending.PullRequest
			pr.Number++
			wrong.PullRequest = &pr
			if err = f.s.ReceiveNodeDelivery(ctx, f.node, wrong); err == nil {
				t.Fatal("wrong PR acknowledged")
			}
			wrongGrant := *pending
			wrongGrant.Grant.Generation++
			if err = f.s.ReceiveNodeDelivery(ctx, f.node, wrongGrant); err == nil {
				t.Fatal("wrong grant acknowledged")
			}
			if err = f.s.ReceiveNodeDelivery(ctx, f.owner, *pending); err == nil {
				t.Fatal("wrong actor acknowledged")
			}
			if err = f.s.ReceiveNodeDelivery(ctx, f.node, *pending); err != nil {
				t.Fatal("old observation rejected", err)
			}
			if err = f.s.ReceiveNodeDelivery(ctx, f.node, *pending); err != nil {
				t.Fatal("lost ACK replay failed", err)
			}
			if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
				var after nodeDeliveryBinding
				if err := tx.Get("node_delivery", g.TaskID, &after); err != nil {
					return err
				}
				if !reflect.DeepEqual(after, binding) {
					t.Fatal("original/current grant changed")
				}
				var receipt rejectedDeliveryObservation
				if err := tx.Get("node_delivery_rejected_observation", g.DeliveryID, &receipt); err != nil {
					return err
				}
				if receipt.Receipt.WaitReason != "branch_changed" {
					t.Fatal("incorrect quarantine")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(f.candidate(t), current) {
				t.Fatal("receipt changed candidate")
			}
			if err = f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: *g, Action: "inspect"}); err == nil {
				t.Fatal("old authority restored")
			}
			if err = nodedelivery.Acknowledge(local.DataDir, *pending); err != nil {
				t.Fatal(err)
			}
			if rest, err := nodedelivery.PendingReceipts(local.DataDir, true); err != nil || len(rest) != 0 {
				t.Fatal("prior receipt still gates work", err)
			}
			if successor == nil {
				rebuild()
			}
			if err = f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: *successor, Action: "test"}); err != nil {
				t.Fatal("new grant cannot proceed", err)
			}
			if err = f.s.ReceiveNodeDelivery(ctx, f.node, *pending); err != nil {
				t.Fatal("late replay after archive", err)
			}
			if h.merges != 0 {
				t.Fatal("unexpected merge")
			}
		})
	}
}

func TestInternallyRejectedPRObservationDrainsBeforeRepair(t *testing.T) {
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
	// A genuine closed PR observation is also read-only; no remote CI failure
	// need exist when a local review independently rejects the candidate.
	h.closed = true
	if _, err := local.Advance(ctx, *g); !errors.Is(err, domain.ErrPublicationNotReady) {
		t.Fatal(err)
	}
	pending, err := nodedelivery.PreparedReceipt(local.DataDir, *g, "remote_check_pending")
	if err != nil || pending == nil || pending.PullRequest.State != "closed" {
		t.Fatal("missing closed PR observation", err)
	}
	h.closed = false
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	review := f.claim(t, "review")
	if _, err = f.s.Complete(ctx, f.node, "fixture-reject", review.Run.ID, domain.CompleteRequest{Generation: review.Run.Generation, Status: "succeeded", Quiescent: true, Review: testReview(review, domain.Review{Candidate: g.Spec.Head, Verdict: "changes_requested", Summary: "Fixture change required", Findings: []string{"Fix fixture"}})}); err != nil {
		t.Fatal(err)
	}
	if f.candidate(t).State != "rejected" {
		t.Fatal("internal review didn't reject candidate")
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, *pending); err != nil {
		t.Fatal("historical internal rejection observation:", err)
	}
	if err = nodedelivery.Acknowledge(local.DataDir, *pending); err != nil {
		t.Fatal(err)
	}
	if rest, err := nodedelivery.PendingReceipts(local.DataDir, true); err != nil || len(rest) != 0 {
		t.Fatal("old journal not drained", err)
	}
	if err = f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: *g, Action: "inspect"}); err == nil {
		t.Fatal("old authority restored")
	}
	next := f.claim(t, "implement")
	if next.Run.NodeID != g.NodeID || next.Run.Generation <= g.Generation || h.merges != 0 {
		t.Fatal("wrong repair claim or unexpected merge")
	}
}
