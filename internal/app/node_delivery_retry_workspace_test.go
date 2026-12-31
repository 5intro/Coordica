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
	next, err := f.s.NextNodeDelivery(ctx, f.node)
	if err != nil || next == nil || next.DeliveryID == initial.DeliveryID || next.Spec.Head != initial.Spec.Head || !reflect.DeepEqual(next.Checks, initial.Checks) {
		t.Fatal("retry did not issue new grant for same fixed check contract", err)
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
		return tx.Get("node_delivery_history", initial.DeliveryID, &old)
	}); err != nil {
		t.Fatal("Owner retry lost history", err)
	}
}
