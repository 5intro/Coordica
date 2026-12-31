package nodedelivery

import (
	"context"
	"path/filepath"
	"testing"
)

func TestNodeDeliveryDurableReceiptBeforeRestart(t *testing.T) {
	w, g, f := fixture(t)
	if _, err := w.Advance(context.Background(), g); err != nil {
		t.Fatal(err)
	}
	receipt, err := PreparedReceipt(w.DataDir, g, "")
	if err != nil || receipt == nil {
		t.Fatal(err)
	}
	pending, err := PendingReceipts(w.DataDir, false)
	if err != nil || len(pending) != 1 {
		t.Fatal("missing committed receipt", err)
	}
	if err = Acknowledge(w.DataDir, *receipt); err != nil {
		t.Fatal(err)
	}
	pending, err = PendingReceipts(w.DataDir, false)
	if err != nil || len(pending) != 0 || f.pushes != 0 {
		t.Fatal("ack replay mutated remote state")
	}
	if _, err = w.Advance(context.Background(), g); err != nil {
		t.Fatal(err)
	}
	pending, err = PendingReceipts(w.DataDir, false)
	if err != nil || len(pending) != 1 || pending[0].Stage != "pr_pending" {
		t.Fatal("next operation did not require acknowledgement", err)
	}
}
func TestNodeDeliveryInterruptedLocalTestCannotBeRestarted(t *testing.T) {
	w, g, _ := fixture(t)
	dir := filepath.Join(w.DataDir, "node-delivery")
	if _, err := w.Advance(context.Background(), g); err != nil {
		t.Fatal(err)
	}
	path := receiptPath(dir, g)
	// Model process loss after durable check launch intent, before a stop proof.
	if err := save(path, Receipt{Grant: g, Stage: "test_pending"}); err != nil {
		t.Fatal(err)
	}
	pending, err := PendingReceipts(w.DataDir, true)
	if err != nil || len(pending) != 1 || pending[0].Stage != "test_failed" || pending[0].Evidence.Quiescent {
		t.Fatal("lost check incorrectly stopped", err)
	}
	if err = Acknowledge(w.DataDir, pending[0]); err != nil {
		t.Fatal(err)
	}
	uncertain, err := UncertainLocalTest(w.DataDir)
	if err != nil || !uncertain {
		t.Fatal("receipt acknowledgement improperly proves process stop")
	}
	if _, err = w.Advance(context.Background(), g); err == nil {
		t.Fatal("uncertain local test reran")
	}
}

func TestNodeDeliveryLoadCannotOverwriteStaleGrant(t *testing.T) {
	w, g, _ := fixture(t)
	if _, err := w.Advance(context.Background(), g); err != nil {
		t.Fatal(err)
	}
	stale := cloneGrant(g)
	stale.Spec.RequiredChecks[0] = "different-required-check"
	stale.Checks[0].Name = "different-local-check"
	path := receiptPath(filepath.Join(w.DataDir, "node-delivery"), g)
	if _, err := load(path, stale); err == nil {
		t.Fatal("stale grant accepted")
	}
	if stale.Spec.RequiredChecks[0] != "different-required-check" || stale.Checks[0].Name != "different-local-check" {
		t.Fatal("persisted receipt overwrote caller's stale grant")
	}
	if g.Spec.RequiredChecks[0] != "ci" || g.Checks[0].Name != "test" {
		t.Fatal("clone changed original grant")
	}
}
