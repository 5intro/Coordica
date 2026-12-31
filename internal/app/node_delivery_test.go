package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/nodedelivery"
	"coordica/internal/store"
)

func nodeDeliveryFixture(t *testing.T) (*itFixture, *testPullHost) {
	t.Helper()
	return nodeDeliveryFixtureWithChecks(t, nil)
}

func nodeDeliveryFixtureWithChecks(t *testing.T, checks []domain.Check) (*itFixture, *testPullHost) {
	t.Helper()
	return nodeDeliveryFixtureWithPlan(t, checks, nil)
}
func nodeDeliveryFixtureWithPlan(t *testing.T, checks []domain.Check, suite *domain.TestSuite) (*itFixture, *testPullHost) {
	t.Helper()
	return nodeDeliveryFixtureWithMode(t, checks, suite, "node")
}
func nodeDeliveryFixtureWithMode(t *testing.T, checks []domain.Check, suite *domain.TestSuite, mode string) (*itFixture, *testPullHost) {
	t.Helper()
	return nodeDeliveryFixtureWithLocalCenter(t, checks, suite, mode, false)
}
func nodeDeliveryFixtureWithLocalCenter(t *testing.T, checks []domain.Check, suite *domain.TestSuite, mode string, local bool) (*itFixture, *testPullHost) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("local URL-rewrite executable fixture Linux/macOS only")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python test wrapper unavailable")
	}
	ctx := context.Background()
	f, h := hostedFixture(t)
	f.localCenter = local
	task := f.snapshot(t).Tasks[0]
	shareRaw, err := f.s.CreateWorkShare(ctx, f.owner, "delivery-share", domain.WorkShareCreateRequest{Title: "份额", NodeID: f.node.NodeID})
	share := itDecode[domain.WorkShare](t, shareRaw, err)
	if _, err = f.s.BindTaskWorkShare(ctx, f.owner, "delivery-binding", task.ID, domain.TaskWorkShareRequest{ExpectedVersion: task.Version, WorkShareID: share.ID, Reason: "合成交付"}); err != nil {
		t.Fatal(err)
	}
	// A test-only executable maps exactly the fake HTTPS fixture to the private
	// temporary local bare repository. It rejects every other remote URL.
	wrapper := filepath.Join(t.TempDir(), "fixture-git")
	code := fmt.Sprintf("#!%s\nimport os,sys\na=[%q if x=='https://github.com/owner/repo' else x for x in sys.argv[1:]]\nif any('://' in x for x in a): sys.exit(90)\nos.execv(%q,[%q]+a)\n", python, f.remote, f.g.GitPath, f.g.GitPath)
	if err = os.WriteFile(wrapper, []byte(code), 0700); err != nil {
		t.Fatal(err)
	}
	f.w.Git = gitops.New(wrapper)
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		p.RepositoryURL = "https://github.com/owner/repo"
		p.Publication.DeliveryMode = mode
		if local {
			var n domain.Node
			if err := tx.Get("node", f.node.NodeID, &n); err != nil {
				return err
			}
			n.LocalCenter = true // trusted internal DB fixture, not registration input
			if err = tx.Put("node", n.ID, n); err != nil {
				return err
			}
		}
		if checks != nil {
			p.Checks = checks
		}
		if suite != nil {
			if err := tx.Put("test_suite", suite.ID, *suite); err != nil {
				return err
			}
		}
		return tx.Put("project", p.ID, p)
	}); err != nil {
		t.Fatal(err)
	}
	seedCurrentPolicyBaseline(t, f.s)
	if !local {
		// Legacy Runner cannot claim node-owned delivery work.
		raw, err := f.s.Claim(ctx, f.node, "legacy-node-delivery", domain.ClaimRequest{Capabilities: []domain.Capability{{Tool: "codex", Available: true, Structured: true, Cancel: true}}}, string(f.b))
		if err != nil || string(raw) != "null" {
			t.Fatalf("legacy claim: %s %v", raw, err)
		}
		if got := f.snapshot(t).Tasks[0].DispatchWaitReason; got != "node_delivery_unavailable" {
			t.Fatalf("legacy runner wait reason = %q", got)
		}
		if mode == "node_center_merge" {
			raw, err = f.s.Claim(ctx, f.node, "old-node-delivery-client", domain.ClaimRequest{NodeDeliveryRepository: "owner/repo", Capabilities: recoveryCapabilities("codex")}, string(f.b))
			if err != nil || string(raw) != "null" {
				t.Fatalf("old autonomous client admitted: %s %v", raw, err)
			}
		}
	}
	f.implement(t, "src/feature.txt")
	if err = f.w.Tick(ctx); err != nil || (!local && h.ensures != 0) || (local && h.ensures == 0) {
		t.Fatalf("Center must not publish branch or create PR: %v", err)
	}
	return f, h
}

func localDelivery(t *testing.T, f *itFixture, h *testPullHost) (nodedelivery.Worker, *nodedelivery.Grant) {
	t.Helper()
	ctx := context.Background()
	g, err := f.s.NextNodeDelivery(ctx, f.node)
	if err != nil || g == nil {
		t.Fatal("node grant missing", err)
	}
	candidate := f.candidate(t)
	if g.Spec.Head != candidate.Commit || g.Spec.Head == candidate.Head {
		t.Fatal("delivery did not use distinct fixed candidate")
	}
	bundle, err := f.w.NodeDeliveryBundle(ctx, f.node, *g)
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "节点 工作区")
	if err = f.g.CloneSnapshot(ctx, bundle, gitops.OID(g.Spec.Head), work); err != nil {
		t.Fatal(err)
	}
	local := nodedelivery.Worker{DataDir: t.TempDir(), WorkDir: work, NodeID: f.node.NodeID, Branches: f.w.Git, Pulls: h,
		Authorize: func(ctx context.Context, g nodedelivery.Grant, action string) error {
			return f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: g, Action: action})
		},
		Test: nodedelivery.LocalTest(f.g, work, func(ctx context.Context, g nodedelivery.Grant) (bool, error) {
			scope, err := gitops.NewScope(g.AllowedPaths, g.ProtectedPaths)
			if err != nil {
				return false, err
			}
			result, err := f.g.CheckScope(ctx, work, gitops.OID(g.Spec.Base), gitops.OID(g.Spec.Head), scope)
			return err == nil && result.Scope.Allowed, err
		})}
	return local, g
}

func TestNodeDeliveryFixedCandidateAndNodeOwnsRemoteEffects(t *testing.T) {
	ctx := context.Background()
	f, h := nodeDeliveryFixture(t)
	local, g := localDelivery(t, f, h)
	var err error
	step := func(want string) {
		t.Helper()
		r, err := local.Advance(ctx, *g)
		if err != nil || r.Stage != want {
			t.Fatalf("step %s got %s: %v", want, r.Stage, err)
		}
		if err = f.s.ReceiveNodeDelivery(ctx, f.node, r); err != nil {
			t.Fatal(err)
		}
		if err = f.s.ReceiveNodeDelivery(ctx, f.node, r); err != nil {
			t.Fatal("receipt replay", err)
		}
	}
	step("branch_pending")
	step("pr_pending")
	step("review_wait")
	if h.ensures != 1 || h.creates != 1 || h.merges != 0 {
		t.Fatal("node did not uniquely create PR")
	}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if h.ensures != 1 {
		t.Fatal("Center created or updated PR")
	}
	if _, err = local.Advance(ctx, *g); !errors.Is(err, domain.ErrPublicationNotReady) {
		t.Fatal("self-review replaced review", err)
	}
	f.reviewAndValidate(t)
	h.ci = "success"
	refreshHosted(t, f)
	if f.candidate(t).State != "landing" || h.merges != 0 {
		t.Fatal("Center executed merge instead of reserving node intent")
	}
	if err = f.w.Tick(ctx); err != nil || f.candidate(t).State != "landing" {
		t.Fatal("pending node merge lost across Center tick", err)
	}
	step("merge_pending")
	step("merged")
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if f.candidate(t).State != "landed" || h.merges != 1 || h.creates != 1 {
		t.Fatalf("not reconciled: %s, %d merges", f.candidate(t).State, h.merges)
	}
	actual, err := f.g.Query(ctx, f.remote, "refs/heads/main")
	if err != nil || string(actual) != g.Spec.Head {
		t.Fatal("wrong fixed candidate", err)
	}
}
