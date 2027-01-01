package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/nodedelivery"
	"coordica/internal/store"
)

type NodeDeliveryOperation struct {
	Grant  nodedelivery.Grant `json:"grant"`
	Action string             `json:"action"`
}

// NextNodeDelivery reserves one fixed publication contract for the designated
// authenticated node. A legacy client never calls this endpoint; no fallback.
func (s *Service) NextNodeDelivery(ctx context.Context, a Actor) (*nodedelivery.Grant, error) {
	var result *nodedelivery.Grant
	err := s.DB.Update(ctx, func(tx *store.Tx) error {
		if _, err := nodeConsoleActor(tx, a); err != nil {
			return err
		}
		p, err := getProject(tx)
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if p.Paused {
			return nil
		}
		cs, err := store.List[domain.Candidate](tx, "candidate")
		if err != nil {
			return err
		}
		type option struct {
			candidate string
			offered   time.Time
		}
		var options []option
		for _, c := range cs {
			if c.State != "reviewing" && c.State != "ready_to_land" && c.State != "landing" {
				continue
			}
			g, err := nodeDeliveryContract(tx, a, c.ID)
			if err != nil {
				continue
			}
			var b nodeDeliveryBinding
			if err = tx.Get("node_delivery", g.TaskID, &b); err == nil {
				if b.Phase == "failed" || b.Phase == "merged" || b.Grant.NodeID != a.NodeID {
					continue
				}
				// Once Center has the exact member PR handoff, the member
				// must not poll for a merge grant. A rebuilt candidate with
				// a different head/base can still obtain a new branch lease.
				if g.CenterFinalMerge && b.Phase == "review_wait" && b.Grant.Spec.Head == g.Spec.Head && b.Grant.Spec.Base == g.Spec.Base {
					continue
				}
			} else if !errors.Is(err, domain.ErrNotFound) {
				return err
			}
			options = append(options, option{c.ID, b.LastOffered})
		}
		sort.SliceStable(options, func(i, j int) bool { return options[i].offered.Before(options[j].offered) })
		for _, opt := range options {
			// Existing member receipts may still settle independently. Do
			// not offer new migrated work while a direct write is unknown.
			migrated, err := candidatePublicationMigrationRecorded(tx, opt.candidate)
			if err != nil {
				return err
			}
			if migrated {
				pending, err := unresolvedDirectPublication(tx)
				if err != nil {
					return err
				}
				if pending {
					continue
				}
			}
			binding, err := reserveNodeDelivery(tx, a, opt.candidate)
			if err != nil {
				var problem *domain.Error
				if errors.As(err, &problem) {
					continue
				}
				return err
			}
			binding.LastOffered = s.Now()
			if err = tx.Put("node_delivery", binding.Grant.TaskID, binding); err != nil {
				return err
			}
			result = &binding.Grant
			return nil
		}

		return nil
	})
	return result, err
}

func (s *Service) AuthorizeNodeDelivery(ctx context.Context, a Actor, in NodeDeliveryOperation) error {
	return s.DB.View(ctx, func(tx *store.Tx) error { return authorizeNodeDelivery(tx, a, in.Grant, in.Action) })
}

func (s *Service) ReceiveNodeDelivery(ctx context.Context, a Actor, r nodedelivery.Receipt) error {
	return s.DB.Update(ctx, func(tx *store.Tx) error {
		if _, err := nodeConsoleActor(tx, a); err != nil {
			return err
		}
		if a.NodeID != r.Grant.NodeID {
			return domain.Fail("forbidden", "节点交付回执身份不符")
		}
		if r.Grant.CenterFinalMerge && (r.Stage == "merge_pending" || r.Stage == "merged") {
			return domain.Fail("forbidden", "本项目仅 Center 可提交或确认合并")
		}
		r.Acknowledged = false
		if r.PullRequest != nil {
			f := r.PullRequest
			r.PullRequest = &domain.PullRequestStatus{Number: f.Number, Branch: f.Branch, Head: f.Head, Base: f.Base, State: f.State, MergeCommit: f.MergeCommit}
		}
		var b nodeDeliveryBinding
		if err := tx.Get("node_delivery", r.Grant.TaskID, &b); err != nil {
			if !errors.Is(err, domain.ErrNotFound) {
				return err
			}
			return s.acknowledgeHistoricalDeliveryReceipt(tx, a, r)
		}
		if !reflect.DeepEqual(b.Grant, r.Grant) {
			return s.acknowledgeHistoricalDeliveryReceipt(tx, a, r)
		}
		// Lost response of the identical receipt does not change state.
		if b.LastReceipt != nil && reflect.DeepEqual(*b.LastReceipt, r) {
			return nil
		}
		phase := b.Phase
		if r.Evidence == nil || r.Evidence.Head != r.Grant.Spec.Head {
			return domain.Fail("invalid_result", "缺少固定候选本地检查")
		}
		if len(r.Evidence.Checks) > len(r.Grant.Checks) {
			return domain.Fail("invalid_result", "检查数量不符")
		}
		for i, ch := range r.Evidence.Checks {
			if ch.Name != r.Grant.Checks[i].Name {
				return domain.Fail("invalid_result", "检查名称不符")
			}
			if ch.Output != "" {
				return domain.Fail("invalid_result", "禁止上传原始检查日志")
			}
		}
		if r.Stage != "test_failed" && (!r.Evidence.Quiescent || r.Evidence.SelfReview != "reviewed" || !domain.ChecksPassed(r.Grant.Checks, r.Evidence.Checks)) {
			return domain.Fail("invalid_result", "本地自检不完整")
		}
		switch r.WaitReason {
		case "", "remote_permission", "local_check_failed", "branch_changed", "remote_check_pending", "network_or_operation", "timeout":
		default:
			return domain.Fail("invalid_result", "未知交付等待原因")
		}
		var c domain.Candidate
		if err := tx.Get("candidate", r.Grant.CandidateID, &c); err != nil {
			return err
		}
		if phase == "review_wait" && r.Stage == "review_wait" && checkCurrentDelivery(tx, a, r.Grant) != nil {
			if handled, err := s.acknowledgeInvalidatedDeliveryObservation(tx, a, b, r); handled || err != nil {
				return err
			}
		}
		if c.State == "rejected" && phase == "review_wait" && r.Stage == "review_wait" {
			return s.quarantineRejectedDeliveryObservation(tx, a, c, b, r)
		}
		if err := checkReceiptPR(tx, phase, r); err != nil {
			return err
		}
		// Center may have independently confirmed the merge while this exact
		// node was offline. Drain its journal without changing terminal facts
		// or restoring authority to the finished task.
		if phase == "merged" && c.State == "landed" && c.Commit == r.Grant.Spec.Head &&
			c.PullRequest != nil && c.PullRequest.State == "merged" && r.PullRequest != nil &&
			c.PullRequest.Number == r.PullRequest.Number && (r.Stage != "merged" || c.PullRequest.MergeCommit == r.PullRequest.MergeCommit) {
			return nil
		}
		var t domain.Task
		if err := tx.Get("task", r.Grant.TaskID, &t); err != nil {
			return err
		}
		if t.State == "cancelled" {
			// A receipt from the original node is historical evidence only.
			// No active delivery phase, candidate, PR binding or merge intent
			// may be updated merely to drain an offline node's local journal.
			return s.quarantineCancelledDelivery(tx, a, t, c, b, r)
		}
		if err := checkCurrentDelivery(tx, a, r.Grant); err != nil {
			return err
		}
		switch {
		case phase == "branch" && r.Stage == "branch_pending" && r.WaitReason != "":
		case phase == "pr" && r.Stage == "pr_pending" && r.WaitReason != "":
		case phase == "test" && r.Stage == "test_failed":
			b.Phase = "failed"
		case phase == "test" && r.Stage == "branch_pending":
			b.Phase = "branch"
		case phase == "branch" && r.Stage == "pr_pending":
			b.Phase = "pr"
		case phase == "pr" && r.Stage == "review_wait":
			facts := r.PullRequest
			// Identity only; Center independently observes remote checks, reviews, and
			// branch protection before accepting any PR state as merge-ready.
			pr := pullRequestBinding{TaskID: r.Grant.TaskID, Branch: facts.Branch, Number: facts.Number, Head: facts.Head, Desired: facts.Head, CandidateID: r.Grant.CandidateID}
			if err := tx.Put("pull_request", r.Grant.TaskID, pr); err != nil {
				return err
			}
			b.Phase = "review_wait"
		case phase == "merge" && r.Stage == "merge_pending":
			// A remote mutation may have happened, retain original merge intent.
		case phase == "merge" && r.Stage == "merged":
			// Trigger an immediate independent read, even within the poll backoff.
			b.LastObserved = time.Time{}
			b.Phase = "merged"
		case (phase == "review_wait" || phase == "merge") && r.Stage == "review_wait":
			// Read-only refresh; don't give authority from reported CI/Review.
			if r.WaitReason == "" {
				return nil
			}
		default:
			return domain.Fail("conflict", "节点交付回执阶段不符")
		}
		summary := &domain.NodeDeliverySummary{NodeID: r.Grant.NodeID, Phase: b.Phase, Head: r.Grant.Spec.Head, Checks: r.Evidence.Checks, SelfReview: r.Evidence.SelfReview == "reviewed", WaitReason: r.WaitReason, Quiescent: r.Evidence.Quiescent}
		if r.PullRequest != nil {
			summary.PullRequestNumber = r.PullRequest.Number
		}
		c.NodeDelivery = summary
		c.Version++
		if err := tx.Put("candidate", c.ID, c); err != nil {
			return err
		}
		if b.TestObservedAt.IsZero() && phase == "test" && len(r.Evidence.Checks) > 0 {
			b.TestObservedAt = s.Now()
		}
		b.LastReceipt = &r
		if err := tx.Put("node_delivery", r.Grant.TaskID, b); err != nil {
			return err
		}
		return s.audit(tx, a, "node_delivery.receipt", r.Grant.CandidateID, fmt.Sprintf("phase=%s", b.Phase))
	})
}

// The first receipt can report a new number. Repairs and subsequent
// observations must preserve the originally bound PR, including on restart.
func checkReceiptPR(tx *store.Tx, phase string, r nodedelivery.Receipt) error {
	f, spec := r.PullRequest, r.Grant.Spec
	switch r.Stage {
	case "review_wait", "merge_pending", "merged":
		if f == nil || f.Number < 1 || spec.Number > 0 && f.Number != spec.Number ||
			f.Branch != spec.Branch || f.Head != spec.Head {
			return domain.Fail("invalid_result", "固定 PR 回执不符")
		}
	default:
		if f != nil {
			return domain.Fail("invalid_result", "当前阶段不接受 PR 回执")
		}
		return nil
	}
	if r.Stage == "merged" {
		if _, err := gitops.ParseOID(f.MergeCommit); err != nil || f.State != "merged" {
			return domain.Fail("invalid_result", "缺少已合并固定 PR 回执")
		}
	} else if f.Base != spec.Base || (phase == "pr" && f.State != "open") {
		return domain.Fail("invalid_result", "固定 PR 主线或状态不符")
	}
	if phase == "pr" {
		return nil
	}
	var bound pullRequestBinding
	if err := tx.Get("pull_request", r.Grant.TaskID, &bound); err != nil {
		return err
	}
	if bound.Number != f.Number || bound.Branch != f.Branch || bound.CandidateID != r.Grant.CandidateID ||
		bound.Head != f.Head || bound.Desired != f.Head {
		return domain.Fail("invalid_result", "原 PR 绑定已变化")
	}
	return nil
}

func (w *Integrator) NodeDeliveryBundle(ctx context.Context, a Actor, g nodedelivery.Grant) (string, error) {
	if err := w.Service.AuthorizeNodeDelivery(ctx, a, NodeDeliveryOperation{Grant: g, Action: "test"}); err != nil {
		return "", err
	}
	head, err := gitops.ParseOID(g.Spec.Head)
	if err != nil {
		return "", err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	path := filepath.Join(w.Service.Dir, "delivery-inputs", Hash(g.TaskID+"/"+g.CandidateID+"/"+g.Spec.Head)+".bundle")
	if _, err = os.Stat(path); err == nil {
		return path, nil
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	_, err = w.Git.CreateSnapshotBundle(ctx, w.repo(), head, path)
	return path, err
}

// A node owns the already-persisted merge intent. Do not infer that it failed
// merely because the target stays at its original value while offline.
// Even a merged receipt only requests independent verification.
func (w *Integrator) nodeMergeWaiting(ctx context.Context, in domain.Intent) (bool, error) {
	var waiting, observe bool
	var project domain.Project
	var c domain.Candidate
	var t domain.Task
	var binding pullRequestBinding
	err := w.Service.DB.Update(ctx, func(tx *store.Tx) error {
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		if !domain.NodeFinalMerge(p) || in.PublicationMode != "github" {
			return nil
		}
		project = p
		if err = tx.Get("candidate", in.CandidateID, &c); err != nil {
			return err
		}
		var b nodeDeliveryBinding
		if err = tx.Get("node_delivery", c.TaskID, &b); errors.Is(err, domain.ErrNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		waiting = b.MergeIntentID == in.ID
		if !waiting || w.PullRequests == nil || w.Service.Now().Sub(b.LastObserved) < 10*time.Second {
			return nil
		}
		if err = tx.Get("task", c.TaskID, &t); err != nil {
			return err
		}
		if err = tx.Get("pull_request", c.TaskID, &binding); err != nil {
			return err
		}
		if binding.Number != in.PullRequestNumber || binding.CandidateID != c.ID || binding.Head != in.Desired ||
			binding.Desired != in.Desired || binding.Branch != b.Grant.Spec.Branch || c.Commit != in.Desired || c.Main != in.Expected {
			return nil
		}
		b.LastObserved = w.Service.Now()
		observe = true
		return tx.Put("node_delivery", c.TaskID, b)
	})
	if err != nil || !waiting || !observe {
		return waiting, err
	}
	// Positive remote evidence may reconcile an applied merge even when the
	// original node cannot return its receipt after a disconnect or revocation.
	// An unchanged target never constitutes proof that an in-flight merge failed.
	bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	facts, err := w.PullRequests.Inspect(bounded, pullSpec(project, t, c, binding))
	if err != nil || facts.State != "merged" || facts.Number != binding.Number || facts.Head != in.Desired || facts.Branch != binding.Branch || facts.MergeCommit == "" {
		return true, nil
	}
	// A different PR can put the same candidate on main. Fetch the actual
	// target and require candidate -> observed PR merge commit -> target.
	merge, err := gitops.ParseOID(facts.MergeCommit)
	if err != nil {
		return true, nil
	}
	latest, err := w.Base(bounded)
	if err != nil || latest == in.Expected {
		return true, nil
	}
	inMerge, err := w.Git.IsAncestor(bounded, w.repo(), gitops.OID(in.Desired), merge)
	if err != nil || !inMerge {
		return true, nil
	}
	onTarget, err := w.Git.IsAncestor(bounded, w.repo(), merge, gitops.OID(latest))
	return err != nil || !onTarget, nil
}

func validDeliveryRepository(name string) string {
	if parsed, err := domain.GitHubRepository("https://github.com/" + name); err == nil && parsed == name {
		return name
	}
	return ""
}
func validNodeCenterMergeVersion(v int) int {
	if v == domain.NodeCenterMergeVersion {
		return v
	}
	return 0
}
func nodeDeliveryEligible(p domain.Project, n domain.Node) bool {
	if n.LocalCenter && domain.NodeFinalMerge(p) {
		return false
	}
	if !domain.NodePublication(p) {
		return true
	}
	repo, err := domain.GitHubRepository(p.RepositoryURL)
	if err == nil && domain.NodeCenterFinalMerge(p) && n.LocalCenter {
		return true
	}
	return err == nil && n.NodeDeliveryRepository == repo &&
		(!domain.NodeCenterFinalMerge(p) || n.NodeCenterMergeVersion == domain.NodeCenterMergeVersion)
}

func nodeDeliveryQuiet(tx *store.Tx) error {
	bindings, err := store.List[nodeDeliveryBinding](tx, "node_delivery")
	if err != nil {
		return err
	}
	for _, b := range bindings {
		if b.Phase != "merged" {
			return domain.Fail("conflict", "原节点交付尚未核对，不可切换交付方式")
		}
		var c domain.Candidate
		if err = tx.Get("candidate", b.Grant.CandidateID, &c); err != nil {
			return err
		}
		if c.State != "landed" {
			return domain.Fail("conflict", "原节点合并尚未由中心核对")
		}
	}
	return nil
}

// RetryNodeDeliveryTest is an explicit Owner action. Only a failed local
// test with positive process-stop evidence can be reset. An unknown outcome,
// branch/PR write or merge intent cannot use this retry to discard evidence.
func (s *Service) RetryNodeDeliveryTest(ctx context.Context, a Actor, key, id string, in domain.VersionRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	return s.mutate(ctx, a, key, "node_delivery."+id+".retry_test", in, func(tx *store.Tx) (any, error) {
		var c domain.Candidate
		if err := tx.Get("candidate", id, &c); err != nil {
			return nil, err
		}
		if err := version(c.Version, in.ExpectedVersion); err != nil {
			return nil, err
		}
		var b nodeDeliveryBinding
		if err := tx.Get("node_delivery", c.TaskID, &b); err != nil {
			return nil, err
		}
		if b.Phase != "failed" || b.Grant.CandidateID != id || b.LastReceipt == nil || b.LastReceipt.Stage != "test_failed" || b.LastReceipt.Evidence == nil || !b.LastReceipt.Evidence.Quiescent || b.LastReceipt.PullRequest != nil || b.MergeIntentID != "" {
			return nil, domain.Fail("conflict", "原检查未确认停止，或已经开始远端交付")
		}
		node := Actor{Role: "node", NodeID: b.Grant.NodeID, ID: b.Grant.NodeID}
		if _, err := nodeDeliveryContract(tx, node, id); err != nil {
			return nil, err
		}
		if err := tx.Put("node_delivery_history", b.Grant.DeliveryID, b); err != nil {
			return nil, err
		}
		if err := tx.Delete("node_delivery", c.TaskID); err != nil {
			return nil, err
		}
		c.Version++
		c.NodeDelivery = nil
		if err := tx.Put("candidate", id, c); err != nil {
			return nil, err
		}
		return c, s.audit(tx, a, "node_delivery.retry_test", id, b.Grant.DeliveryID)
	})
}

// Owner presentation is derived, never a permission grant.
func deliveryPresentation(tx *store.Tx, p domain.Project, c *domain.Candidate, now time.Time) error {
	if migration, found, err := readCandidateMigration(tx, c.TaskID); err != nil {
		return err
	} else if found {
		receipt := migration.Receipt
		c.DeliveryMigration = &receipt
	}
	var effErr error
	p, effErr = effectiveCandidatePublication(tx, p, *c)
	if effErr != nil {
		return effErr
	}
	if !domain.NodePublication(p) || c.Commit == "" || c.State == "landed" {
		return nil
	}
	local, err := localCenterCandidate(tx, p, *c)
	if err != nil {
		// Keep snapshot readable when publication authority is fenced.
		if c.NodeDelivery == nil {
			c.NodeDelivery = &domain.NodeDeliverySummary{Phase: "waiting", Head: c.Commit}
		}
		c.NodeDelivery.WaitReason = "node_delivery_unavailable"
		return nil
	}
	if local {
		return nil
	}
	var t domain.Task
	if err := tx.Get("task", c.TaskID, &t); err != nil {
		return err
	}
	if c.NodeDelivery == nil {
		c.NodeDelivery = &domain.NodeDeliverySummary{Phase: "waiting", Head: c.Commit}
	}
	v := c.NodeDelivery
	nodeID, err := developmentNode(tx, t)
	if err != nil {
		return err
	}
	if migration, found, err := readCandidateMigration(tx, t.ID); err != nil {
		return err
	} else if found && migration.Receipt.State == "active" {
		nodeID = migration.Receipt.NodeID
	}
	if nodeID == "" {
		v.WaitReason = "unbound_node"
		return nil
	}
	v.NodeID = nodeID
	var n domain.Node
	if err = tx.Get("node", nodeID, &n); err != nil {
		return err
	}
	switch {
	case n.Revoked:
		v.WaitReason = "revoked_node"
	case n.Draining || n.DisabledNewWork:
		v.WaitReason = "node_disabled"
	case n.LastSeen.IsZero() || now.Sub(n.LastSeen) > 30*time.Second:
		v.WaitReason = "offline_node"
	case !nodeDeliveryEligible(p, n):
		v.WaitReason = "node_delivery_unavailable"
	default:
		if v.Phase == "waiting" {
			v.WaitReason = "awaiting_node"
		}
	}
	return nil
}
