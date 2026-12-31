package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/nodedelivery"
	"coordica/internal/store"
)

func TestOwnerDeliveryRetryUsesFreshCheckoutAndRetainsFailedOutputs(t *testing.T) {
	ctx := context.Background()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python fixture unavailable")
	}
	sentinel := filepath.Join(t.TempDir(), "allow-success")
	// Same exact check contract in both grants: first run writes its declared
	// output then exits 1; after the fixture condition changes, second run
	// writes a separate output and exits 0. Output is not an execution input.
	checks := []domain.Check{{Name: "declared-output", Command: python,
		Args:           []string{"-c", "import pathlib,sys; ok=pathlib.Path(sys.argv[1]).exists(); pathlib.Path('result.txt').write_text('success' if ok else 'failure'); sys.exit(0 if ok else 1)", sentinel},
		TimeoutSeconds: 10, OutputPaths: []string{"result.txt"}}}
	// The Center's existing candidate validation runs first. Let that
	// fixture pass, then change only the local check's external condition.
	if err = os.WriteFile(sentinel, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	f, h := nodeDeliveryFixtureWithChecks(t, checks)
	data := t.TempDir()
	prepare := func(grant *nodedelivery.Grant) nodedelivery.Worker {
		t.Helper()
		work := nodedelivery.Workspace(data, *grant)
		if _, err := os.Stat(work); os.IsNotExist(err) {
			if err = os.MkdirAll(filepath.Dir(work), 0700); err != nil {
				t.Fatal(err)
			}
			bundle, e := f.w.NodeDeliveryBundle(ctx, f.node, *grant)
			if e != nil {
				t.Fatal(e)
			}
			if e = f.g.CloneSnapshot(ctx, bundle, gitops.OID(grant.Spec.Head), work); e != nil {
				t.Fatal(e)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		return nodedelivery.Worker{DataDir: data, WorkDir: work, NodeID: f.node.NodeID, Branches: f.w.Git, Pulls: h,
			Authorize: func(ctx context.Context, g nodedelivery.Grant, action string) error {
				return f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: g, Action: action})
			},
			Test: nodedelivery.LocalTest(f.g, work, func(ctx context.Context, g nodedelivery.Grant) (bool, error) {
				scope, e := gitops.NewScope(g.AllowedPaths, g.ProtectedPaths)
				if e != nil {
					return false, e
				}
				result, e := f.g.CheckScope(ctx, work, gitops.OID(g.Spec.Base), gitops.OID(g.Spec.Head), scope)
				return e == nil && result.Scope.Allowed, e
			})}
	}
	initial, err := f.s.NextNodeDelivery(ctx, f.node)
	if err != nil || initial == nil {
		t.Fatal("initial grant missing", err)
	}
	if err = os.Remove(sentinel); err != nil {
		t.Fatal(err)
	}
	prior := prepare(initial)
	first, err := prior.Advance(ctx, *initial)
	if err == nil || first.Stage != "test_failed" || first.Evidence == nil || !first.Evidence.Quiescent || len(first.Evidence.Checks) != 1 || first.Evidence.Checks[0].Passed {
		t.Fatalf("expected stopped failure with declared output: %+v %v", first, err)
	}
	oldOutput := filepath.Join(prior.WorkDir, "result.txt")
	if b, e := os.ReadFile(oldOutput); e != nil || string(b) != "failure" {
		t.Fatal("old output unavailable", e)
	}
	if err = f.g.VerifyClean(ctx, prior.WorkDir, gitops.OID(initial.Spec.Head)); err == nil {
		t.Fatal("old declared output incorrectly accepted as initial input")
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, first); err != nil {
		t.Fatal(err)
	}
	// Only explicit Owner retry produces new authority. Same grant replay
	// remains failed even after the check's external condition changes.
	if err = os.WriteFile(sentinel, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	if replay, err := prior.Advance(ctx, *initial); err == nil || replay.Stage != "test_failed" {
		t.Fatal("same grant automatically retried", err)
	}
	candidate := f.candidate(t)
	if _, err = f.s.RetryNodeDeliveryTest(ctx, f.node, "unauthorized-retry", candidate.ID, domain.VersionRequest{ExpectedVersion: candidate.Version}); err == nil {
		t.Fatal("node reset its own failed grant")
	}
	if _, err = f.s.RetryNodeDeliveryTest(ctx, f.owner, "owner-retry", candidate.ID, domain.VersionRequest{ExpectedVersion: candidate.Version}); err != nil {
		t.Fatal(err)
	}
	// The first HTTP response was lost: the local journal still gates future
	// admission even though Center has durably accepted the failed receipt.
	pending, err := nodedelivery.PendingReceipts(data, true)
	if err != nil || len(pending) != 1 || !reflect.DeepEqual(pending[0], first) {
		t.Fatalf("lost response did not leave original receipt pending: %v", err)
	}
	afterRetry := f.candidate(t)
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, pending[0]); err != nil {
		t.Fatal("archived receipt not acknowledged before next grant", err)
	}
	if !reflect.DeepEqual(afterRetry, f.candidate(t)) {
		t.Fatal("historical acknowledgement changed candidate")
	}
	next, err := f.s.NextNodeDelivery(ctx, f.node)
	if err != nil || next == nil || next.DeliveryID == initial.DeliveryID || next.Spec.Head != initial.Spec.Head || !reflect.DeepEqual(next.Checks, initial.Checks) {
		t.Fatal("retry did not issue new grant for same fixed check contract", err)
	}
	// Another lost response, now with an active successor grant. Reject
	// altered payload and unauthenticated/revoked actor; neither may seal
	// the local journal nor modify either grant.
	altered := pending[0]
	altered.WaitReason = "timeout"
	if reflect.DeepEqual(altered, pending[0]) {
		altered.WaitReason = "network_or_operation"
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, altered); err == nil {
		t.Fatal("altered archival receipt acknowledged")
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.owner, pending[0]); err == nil {
		t.Fatal("wrong actor acknowledged archival receipt")
	}
	wrongGrant := pending[0]
	wrongGrant.Grant.Generation++
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, wrongGrant); err == nil {
		t.Fatal("altered historical grant acknowledged")
	}
	var originalNode domain.Node
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		if err := tx.Get("node", f.node.NodeID, &originalNode); err != nil {
			return err
		}
		revoked := originalNode
		revoked.Revoked = true
		return tx.Put("node", revoked.ID, revoked)
	}); err != nil {
		t.Fatal(err)
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, pending[0]); err == nil {
		t.Fatal("revoked actor acknowledged archival receipt")
	}
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		return tx.Put("node", originalNode.ID, originalNode)
	}); err != nil {
		t.Fatal(err)
	}
	if err = f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: *initial, Action: "test"}); err == nil {
		t.Fatal("archival acknowledgement restored old authority")
	}
	var before, after nodeDeliveryBinding
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		return tx.Get("node_delivery", initial.TaskID, &before)
	}); err != nil {
		t.Fatal(err)
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, pending[0]); err != nil {
		t.Fatal("archived receipt not acknowledged with successor active", err)
	}
	if err = nodedelivery.Acknowledge(data, pending[0]); err != nil {
		t.Fatal("local journal not sealed", err)
	}
	if rest, err := nodedelivery.PendingReceipts(data, true); err != nil || len(rest) != 0 {
		t.Fatal("old receipt still gates admission", err)
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		return tx.Get("node_delivery", initial.TaskID, &after)
	}); err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("archival receipt changed active grant", err)
	}
	repeat, err := f.s.NextNodeDelivery(ctx, f.node)
	if err != nil || repeat == nil || repeat.DeliveryID != next.DeliveryID || nodedelivery.Workspace(data, *repeat) != nodedelivery.Workspace(data, *next) {
		t.Fatal("same grant workspace identity changed", err)
	}
	newWorker := prepare(next)
	if newWorker.WorkDir == prior.WorkDir {
		t.Fatal("retry reused failed workspace")
	}
	if err = f.g.VerifyClean(ctx, newWorker.WorkDir, gitops.OID(next.Spec.Head)); err != nil {
		t.Fatal("new workspace not clean", err)
	}
	second, err := newWorker.Advance(ctx, *next)
	if err != nil || second.Stage != "branch_pending" || second.Evidence == nil || len(second.Evidence.Checks) != 1 || !second.Evidence.Checks[0].Passed {
		t.Fatalf("fresh retry failed: %+v %v", second, err)
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, second); err != nil {
		t.Fatal(err)
	}
	if b, e := os.ReadFile(oldOutput); e != nil || string(b) != "failure" {
		t.Fatal("prior output mutated", e)
	}
	if b, e := os.ReadFile(filepath.Join(newWorker.WorkDir, "result.txt")); e != nil || string(b) != "success" {
		t.Fatal("new evidence missing", e)
	}
	if oldReceipt, err := prior.Advance(ctx, *initial); err == nil || oldReceipt.Stage != "test_failed" {
		t.Fatal("old receipt lost", err)
	}
	if h.ensures != 0 || h.merges != 0 {
		t.Fatal("test reached GitHub operation")
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		var old nodeDeliveryBinding
		if err := tx.Get("node_delivery_history", initial.DeliveryID, &old); err != nil {
			return err
		}
		if !reflect.DeepEqual(old.Grant, *initial) || old.LastReceipt == nil || !reflect.DeepEqual(*old.LastReceipt, first) {
			t.Fatal("historical grant or exact accepted receipt mutated")
		}
		return nil
	}); err != nil {
		t.Fatal("Owner retry lost history", err)
	}
}
