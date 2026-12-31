package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/localfile"
	"coordica/internal/nodedelivery"
)

func (r *Runner) nodeCenterMergeVersion() int {
	if r.deliveryRepository() != "" {
		return domain.NodeCenterMergeVersion
	}
	return 0
}
func (r *Runner) deliveryRepository() string {
	name := r.config.NodeDeliveryRepository
	if name == "" || !filepath.IsAbs(r.config.NodeDeliveryTokenFile) {
		return ""
	}
	parsed, err := domain.GitHubRepository("https://github.com/" + name)
	if err != nil || parsed != name || localfile.CheckPrivate(r.config.NodeDeliveryTokenFile) != nil {
		return ""
	}
	return name
}

// Occupy a real Runner slot and prevent supervised software restart while a
// local test or publication operation is in flight. Presence remains live.
func (r *Runner) startNodeDelivery(ctx context.Context, workers *sync.WaitGroup) bool {
	const id = "node-delivery"
	r.mu.Lock()
	if r.active[id] {
		r.mu.Unlock()
		return false
	}
	r.active[id] = true
	r.mu.Unlock()
	workers.Add(1)
	go func() {
		defer workers.Done()
		defer func() { r.mu.Lock(); delete(r.active, id); r.mu.Unlock() }()
		if err := r.nodeDeliveryTick(ctx); err != nil {
			// Do not surface process output, remote errors or local credential paths.
			r.report("node_delivery.waiting", "", "节点自主交付等待核对：本地检查、权限、网络或 GitHub 门禁")
		}
	}()
	return true
}

func (r *Runner) nodeDeliveryTick(ctx context.Context) error {
	var g *nodedelivery.Grant
	if _, err := r.json(ctx, "POST", "/api/v1/runner/node-delivery/next", "", struct{}{}, &g); err != nil {
		return err
	}
	if g == nil {
		return nil
	}
	if g.DeliveryID == "" || g.NodeID != r.config.NodeID || g.Spec.Repository != r.deliveryRepository() {
		return errors.New("foreign node or repository grant")
	}
	work := nodedelivery.Workspace(r.config.DataDir, *g)
	dir := filepath.Dir(work)
	if _, err := os.Stat(work); errors.Is(err, os.ErrNotExist) {
		if err = os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		// Download a Center-issued snapshot of the fixed candidate, not the source
		// implementation checkout. Atomic temporary file never becomes a worktree
		// before complete authenticated transfer and exact SHA verification.
		f, err := os.CreateTemp(dir, "input-*.bundle")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = r.json(ctx, "POST", "/api/v1/runner/node-delivery/input", "", g, f)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		head, err := gitops.ParseOID(g.Spec.Head)
		if err != nil {
			return err
		}
		if err = r.git.CloneSnapshot(ctx, f.Name(), head, work); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	authorize := func(ctx context.Context, g nodedelivery.Grant, action string) error {
		_, err := r.json(ctx, "POST", "/api/v1/runner/node-delivery/authorize", "", map[string]any{"grant": g, "action": action}, nil)
		return err
	}
	localTest := nodedelivery.LocalTest(r.git, work, func(ctx context.Context, g nodedelivery.Grant) (bool, error) {
		// Deterministic local self-check: diff is within the approved task scope.
		// This does not stand in for the existing independent agent review.
		scope, err := gitops.NewScope(g.AllowedPaths, g.ProtectedPaths)
		if err != nil {
			return false, err
		}
		result, err := r.git.CheckScope(ctx, work, gitops.OID(g.Spec.Base), gitops.OID(g.Spec.Head), scope)
		return err == nil && result.Scope.Allowed, err
	})
	worker, err := nodedelivery.GitHubWorker(r.config.DataDir, work, r.config.NodeID, g.Spec.Repository, r.config.NodeDeliveryTokenFile, r.git, authorize, localTest)
	if err != nil {
		return err
	}
	receipt, advanceErr := worker.Advance(ctx, *g)
	if receipt.Evidence != nil {
		prepared, err := nodedelivery.PreparedReceipt(r.config.DataDir, *g, nodeDeliveryWaitReason(advanceErr, receipt.Stage))
		if err != nil {
			return err
		}
		if prepared != nil {
			ackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if _, err = r.json(ackCtx, "POST", "/api/v1/runner/node-delivery/receipt", "", prepared, nil); err != nil {
				return err
			}
			if err = nodedelivery.Acknowledge(r.config.DataDir, *prepared); err != nil {
				return err
			}
		}
	}

	if advanceErr != nil {
		r.report("node_delivery.stage", g.RunID, receipt.Stage+":"+receipt.WaitReason)
		return advanceErr
	}
	r.report("node_delivery.stage", g.RunID, receipt.Stage)
	return nil
}

func nodeDeliveryWaitReason(err error, stage string) string {
	if err == nil {
		return ""
	}
	switch {
	case stage == "test_failed":
		return "local_check_failed"
	case errors.Is(err, domain.ErrPublicationNotReady):
		return "remote_check_pending"
	case errors.Is(err, gitops.ErrCAS):
		return "branch_changed"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case strings.Contains(err.Error(), "GitHub HTTP 401") || strings.Contains(err.Error(), "GitHub HTTP 403"):
		return "remote_permission"
	default:
		return "network_or_operation"
	}
}

// Flush the original node delivery receipt before any new claim. At most one
// receipt per idle iteration; no remote publication or check is replayed.
func (r *Runner) flushNodeDelivery(ctx context.Context) (bool, error) {
	r.mu.Lock()
	active := r.active["node-delivery"]
	r.mu.Unlock()
	if active {
		return false, nil
	}
	pending, err := nodedelivery.PendingReceipts(r.config.DataDir, true)
	if err != nil {
		return true, err
	}
	if len(pending) == 0 {
		return false, nil
	}
	bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err = r.json(bounded, "POST", "/api/v1/runner/node-delivery/receipt", "", pending[0], nil); err != nil {
		return true, err
	}
	if err = nodedelivery.Acknowledge(r.config.DataDir, pending[0]); err != nil {
		return true, err
	}
	return len(pending) > 1, nil
}
