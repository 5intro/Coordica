package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/process"
	"coordica/internal/store"
)

// Claim resolves a Git baseline only when implementable work is waiting. Polling
// an idle/paused node must not fetch the remote repository every second.
func (w *Integrator) Claim(ctx context.Context, a Actor, key string, req domain.ClaimRequest) (json.RawMessage, error) {
	if a.Role != "node" {
		return nil, domain.Fail("forbidden", "只有Runner可领取执行")
	}
	if err := domain.ValidateCapabilities(req.Capabilities); err != nil {
		return nil, err
	}
	if err := validatePreflights(req); err != nil {
		return nil, err
	}
	var readyTask *domain.Task
	var reviewWaiting bool
	e := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		blocked, e := unknownConsultation(tx)
		if e != nil {
			return e
		}
		if blocked {
			return nil
		}
		if p.Paused {
			return nil
		}
		var n domain.Node
		if e = tx.Get("node", a.NodeID, &n); e != nil {
			return e
		}
		if n.Draining || n.DisabledNewWork {
			return nil
		}
		if n.Revoked {
			return domain.Fail("forbidden", "节点已撤销")
		}
		bound := false
		if windowsAdmissionNode(n) {
			var allowed bool
			bound, allowed, e = freshWindowsClaimPresence(tx, n, req, w.Service.Now())
			if e != nil {
				return e
			}
			if !allowed {
				return nil
			}
		}
		n.Capabilities = req.Capabilities
		copyPreflightReceipt(&n, req)
		n.NodeDeliveryRepository = validDeliveryRepository(req.NodeDeliveryRepository)
		n.NodeCenterMergeVersion = validNodeCenterMergeVersion(req.NodeCenterMergeVersion)
		n.FixedHandoffVersion = req.FixedHandoffVersion
		runs, e := store.List[domain.Run](tx, "run")
		if e != nil {
			return e
		}
		busy, e := nodeSlotCount(tx, n, runs)
		if e != nil {
			return e
		}
		if busy >= n.Capacity {
			return nil
		}
		tasks, e := store.List[domain.Task](tx, "task")
		if e != nil {
			return e
		}
		settings, e := automation(tx)
		if e != nil {
			return e
		}
		for _, t := range tasks {
			if readyTask != nil && t.State != "awaiting_integration" {
				continue
			}
			shareOK, shareErr := shareClaimEligible(tx, t, n)
			if shareErr != nil {
				return shareErr
			}
			if !shareOK {
				continue
			}

			if !assignmentContextCompatible(req, t) || !codexPilotClaimEligible(w.Service.CodexPilotRouting, t, n.ID) {
				continue
			}
			// A fixed review uses a locally prepared immutable commit and must
			// not wait for a different implementation's remote baseline.
			if t.State == "awaiting_integration" && t.ApprovedVersion > 0 && t.HoldReason == "" && t.CurrentRunID == "" && t.CurrentCandidateID != "" {
				var c domain.Candidate
				if e = tx.Get("candidate", t.CurrentCandidateID, &c); e != nil {
					return e
				}
				if c.State == "reviewing" && c.Review == nil {
					reviewWaiting = true
				}
			}
			if readyTask != nil {
				continue
			}
			// An eligible first-claim recovery must have a live baseline
			// even though its stored hold has not yet been cleared.
			if t.HoldReason != "" && bound && automaticPreclaimRecovery(settings, t, n, runs) {
				t.HoldReason = ""
			}
			if t.State != "ready" || t.ApprovedVersion == 0 || t.HoldReason != "" || t.CurrentRunID != "" || t.Verification != nil ||
				!nodeDeliveryEligible(p, n) || domain.NodePublication(p) && !taskDirected(t) {
				continue
			}
			if deliveryHolding(t) {
				o := t.DeliveryOutcome
				// Only an exact one-use authorization makes held delivery
				// a potential implementation. Actual claim reads live main.
				ok, err := claimDeliveryContinuation(tx, p, t, n, req, o.ResumeMain, w.Service.Now())
				if err != nil {
					return err
				}
				if !ok {
					continue
				}
			}
			gate, err := assessClaimGate(tx, n, t, req, "implement", t.Tool, settings)
			if err != nil {
				return err
			}
			if gate.Code != "" {
				continue
			}
			readyTask = &t
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	if reviewWaiting {
		// Reuse the full transactional claim gates. A failed speculative
		// review leaves the request key free for the ordinary claim below.
		raw, err := w.Service.claim(ctx, a, key, req, "", true)
		if !errors.Is(err, errNoFixedReview) {
			return raw, err
		}
	}
	var base string
	if readyTask != nil {
		// A lost reply may already name a Run (or no assignment at all).
		// Unrelated ready work must not make that receipt depend on Git.
		if raw, found, err := replayMutation(ctx, w.Service, a, key, "run.claim", req, claimAuthority(a)); err != nil || found {
			return raw, err
		}
		base, e = w.repositoryBase(ctx, "claim_baseline", false)
		if e != nil {
			if repositoryUnavailableError(e) {
				return nil, e
			}
			return nil, claimCloneDiagnostic(e, a.NodeID, *readyTask)
		}
	}
	// The transactional use case independently revalidates all authority. The
	// preceding read is an I/O optimization, never a reservation or permission.
	return w.Service.Claim(ctx, a, key, req, base)
}

func claimCloneDiagnostic(err error, nodeID string, readyTask domain.Task) error {
	var gitFailure *gitops.Error
	if !errors.As(err, &gitFailure) || gitFailure.Op != "clone" || gitFailure.ExitCode <= 0 || !errors.Is(err, gitops.ErrGit) ||
		errors.Is(err, process.ErrTreeNotStopped) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	// The clone returned before the claim transaction for this attempt. A
	// prior request with a lost response may have already obtained a Run.
	message := fmt.Sprintf("中心未能克隆执行仓库。本次请求未新建 Run。请联系 Owner 核对中心配置的 Git 仓库和目标分支。节点 %s。", nodeID)
	if readyTask.CodexPilotNodeID == nodeID {
		message += fmt.Sprintf("待核对任务 %s。", readyTask.ID)
	}
	// Keep the preflight task ID in the Center log for unpinned work.
	// Do not forward the Git error, whose stderr may contain private paths.
	return fmt.Errorf("claim repository clone (preflight task %s): %w", readyTask.ID,
		domain.Fail("claim_repository_unavailable", message))
}
