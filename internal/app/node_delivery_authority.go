package app

import (
	"errors"
	"reflect"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/nodedelivery"
	"coordica/internal/store"
)

// nodeDeliveryBinding is deliberately separate from the ordinary Run grant.
// A prepared integration candidate can have a different SHA than the
// implementation Run. It retains the original authority across restart.
type nodeDeliveryBinding struct {
	Grant          nodedelivery.Grant
	Phase          string
	MergeIntentID  string
	LastReceipt    *nodedelivery.Receipt
	LastOffered    time.Time
	LastObserved   time.Time
	TestObservedAt time.Time
}

// nodeDeliveryContract derives a fixed publication contract solely from
// authenticated Center state. Only the project mode's exclusive orchestrator
// may call reservation; this helper alone cannot activate a node delivery.
func nodeDeliveryContract(tx *store.Tx, a Actor, candidateID string) (nodedelivery.Grant, error) {
	var g nodedelivery.Grant
	n, err := nodeConsoleActor(tx, a)
	if err != nil {
		return g, err
	}
	if n.Draining || n.DisabledNewWork {
		return g, domain.Fail("forbidden", "节点不接受新交付")
	}
	p, err := getProject(tx)
	if err != nil {
		return g, err
	}
	var c domain.Candidate
	if err = tx.Get("candidate", candidateID, &c); err != nil {
		return g, err
	}
	p, err = effectiveCandidatePublication(tx, p, c)
	if err != nil {
		return g, err
	}
	if !domain.NodePublication(p) || !nodeDeliveryEligible(p, n) || domain.NodeCenterFinalMerge(p) && n.LocalCenter {
		return g, domain.Fail("conflict", "项目未配置 GitHub 交付")
	}
	if err = domain.ValidatePublication(p); err != nil {
		return g, err
	}
	repo, err := domain.GitHubRepository(p.RepositoryURL)
	if err != nil {
		return g, err
	}
	var t domain.Task
	if err = tx.Get("task", c.TaskID, &t); err != nil {
		return g, err
	}
	bound, err := assignedShareTask(tx, t, n.ID)
	if err != nil {
		return g, err
	}
	migration, migrated, err := readCandidateMigration(tx, t.ID)
	if err != nil {
		return g, err
	}
	if migrated && migration.Receipt.State == "active" && migration.Receipt.NodeID == n.ID {
		bound = true
	}
	mergeRouteOK := t.MergeNodeID == "" || domain.NodeFinalMerge(p) && t.MergeNodeID == a.NodeID || domain.NodeCenterFinalMerge(p) && t.MergeNodeID == "center"
	if !mergeRouteOK || !bound || !candidateAuthority(tx, t, p, c) || t.State != "awaiting_integration" ||
		(c.State != "reviewing" && c.State != "ready_to_land" && c.State != "landing") {
		return g, domain.Fail("forbidden", "候选、项目或主责节点授权不符")
	}
	var r domain.Run
	if err = tx.Get("run", c.SourceRunID, &r); err != nil {
		return g, err
	}
	if r.NodeID != n.ID || r.TaskID != t.ID || r.Kind != "implement" || r.State != "succeeded" || !r.Quiescent ||
		r.AuthorizationVersion != c.AuthorizationVersion || r.PolicyVersion != c.PolicyVersion {
		return g, domain.Fail("forbidden", "原实现执行不属于当前交付授权")
	}
	if c.Commit == "" || c.Main == "" || r.Generation < 1 {
		return g, domain.Fail("conflict", "候选尚未固定")
	}
	g = nodedelivery.Grant{ProjectID: p.ID, TaskID: t.ID, NodeID: n.ID, RunID: r.ID, CandidateID: c.ID, Generation: r.Generation,
		AuthorizationVersion: c.AuthorizationVersion, PolicyVersion: c.PolicyVersion,
		Spec:   domain.PullRequestSpec{Repository: repo, Branch: "coordica/" + t.ID, TargetBranch: p.TargetBranch, Head: c.Commit, Base: c.Main, Title: t.Title, RequiredChecks: p.Publication.RequiredChecks, ReviewProviders: p.Publication.ReviewProviders},
		Checks: candidateChecks(p, c), AllowedPaths: t.AllowedPaths, ProtectedPaths: p.ProtectedPaths, CenterFinalMerge: domain.NodeCenterFinalMerge(p)}
	if c.CheckPlan != nil {
		// Bind the exact selected suite output authority, not every current
		// project suite. The additional paths are part of the immutable grant
		// and therefore compared during each operation, receipt, and replay.
		// No extra paths means an old grant's existing Checks remain sufficient.
		perCheck := domain.CheckOutputs(g.Checks)
		seen := make(map[string]bool, len(perCheck))
		for _, path := range c.CheckPlan.OutputPaths {
			seen[path] = true
		}
		for _, path := range perCheck {
			if !seen[path] {
				return nodedelivery.Grant{}, domain.Fail("conflict", "固定检查计划缺少已声明的检查输出")
			}
		}
		clear(seen)
		for _, path := range perCheck {
			seen[path] = true
		}
		for _, path := range c.CheckPlan.OutputPaths {
			if !seen[path] {
				g.SuiteOutputPaths = append(g.SuiteOutputPaths, path)
				seen[path] = true
			}
		}
		if _, err = gitops.NewScope(g.SuiteOutputPaths, nil); err != nil {
			return nodedelivery.Grant{}, domain.Fail("conflict", "固定检查计划包含无效输出路径")
		}
	}
	return g, nil
}

// reserveNodeDelivery is called only by the exclusive node-delivery
// orchestrator after selecting the project mode. Never replace an unresolved
// binding, even when a new candidate or different node is now requested.
func reserveNodeDelivery(tx *store.Tx, a Actor, candidateID string) (nodeDeliveryBinding, error) {
	var b nodeDeliveryBinding
	g, err := nodeDeliveryContract(tx, a, candidateID)
	if err != nil {
		return b, err
	}
	if err = tx.Get("node_delivery", g.TaskID, &b); err == nil {
		g.DeliveryID = b.Grant.DeliveryID
		g.PreviousHead = b.Grant.PreviousHead
		g.Spec.Number = b.Grant.Spec.Number
		if reflect.DeepEqual(g, b.Grant) {
			return b, nil
		}
		// A completed PR handoff may be repaired on the same owner. The previous
		// branch + PR identity are retained, only after Center observed that exact
		// head and there is no outstanding merge authorization.
		if b.Phase != "review_wait" || b.MergeIntentID != "" || b.Grant.NodeID != g.NodeID || b.LastReceipt == nil || b.LastReceipt.PullRequest == nil {
			return b, domain.Fail("conflict", "旧节点交付尚未核对，保留原归属")
		}
		var prior pullRequestBinding
		if err = tx.Get("pull_request", g.TaskID, &prior); err != nil {
			return b, err
		}
		if prior.Number != b.LastReceipt.PullRequest.Number || prior.Head != b.Grant.Spec.Head || prior.Desired != prior.Head ||
			prior.CandidateID != b.Grant.CandidateID || prior.Branch != b.Grant.Spec.Branch {
			return b, domain.Fail("conflict", "原 PR 或分支尚未核对")
		}
		// Keep prior journal for audit/replay; a new grant cannot erase the old
		// branch lease. Center's observed binding is overwritten only by new receipt.
		if err = tx.Put("node_delivery_history", b.Grant.DeliveryID, b); err != nil {
			return b, err
		}
		g.PreviousHead = prior.Head
		g.Spec.Number = prior.Number
	} else if !errors.Is(err, domain.ErrNotFound) {
		return b, err
	} else {
		var center pullRequestBinding
		if err = tx.Get("pull_request", g.TaskID, &center); err == nil {
			allowed, e := fixedHandoffDeliveryLease(tx, g, center)
			if e != nil {
				return b, e
			}
			if !allowed {
				return b, domain.Fail("conflict", "现有中心发布绑定尚未移交")
			}
			g.PreviousHead = center.Head
			g.Spec.Number = center.Number
		} else if !errors.Is(err, domain.ErrNotFound) {
			return b, err
		}
	}
	g.DeliveryID = ID("delivery_")
	b = nodeDeliveryBinding{Grant: g, Phase: "test"}
	var c domain.Candidate
	if err = tx.Get("candidate", g.CandidateID, &c); err != nil {
		return b, err
	}
	c.NodeDelivery = &domain.NodeDeliverySummary{NodeID: g.NodeID, Phase: "test", Head: g.Spec.Head}
	c.Version++
	if err = tx.Put("candidate", c.ID, c); err != nil {
		return b, err
	}
	return b, tx.Put("node_delivery", g.TaskID, b)
}

// A candidate can be rebuilt under the same ID. Operations and receipts
// must both match its current SHA, Run, checks and authorization versions.
func checkCurrentDelivery(tx *store.Tx, a Actor, g nodedelivery.Grant) error {
	current, err := nodeDeliveryContract(tx, a, g.CandidateID)
	if err != nil {
		return err
	}
	current.DeliveryID = g.DeliveryID
	current.PreviousHead = g.PreviousHead
	current.Spec.Number = g.Spec.Number
	if !reflect.DeepEqual(current, g) {
		return domain.Fail("forbidden", "固定候选或归属已变化")
	}
	return nil
}

// authorizeNodeDelivery checks the immutable grant against a fresh transaction
// before each operation. No grant can create merge authority from self-review.
// For merge, a future orchestrator must link the original exact landing intent
// after applying the existing independent-review, validation and policy fences.
func authorizeNodeDelivery(tx *store.Tx, a Actor, g nodedelivery.Grant, action string) error {
	var b nodeDeliveryBinding
	if err := tx.Get("node_delivery", g.TaskID, &b); err != nil {
		return err
	}
	if !reflect.DeepEqual(b.Grant, g) {
		return domain.Fail("forbidden", "交付授权版本已变化")
	}
	if err := checkCurrentDelivery(tx, a, g); err != nil {
		return err
	}
	if action == "branch" || action == "pr" || action == "inspect" {
		if _, found, err := readCandidateMigration(tx, g.TaskID); err != nil {
			return err
		} else if found {
			if pending, err := unresolvedDirectPublication(tx); err != nil {
				return err
			} else if pending {
				return domain.Fail("conflict", "另一个远端写入结果未知；先核对原意图")
			}
		}
	}
	if g.CenterFinalMerge && action == "merge" {
		return domain.Fail("forbidden", "本项目仅 Center 可执行最终合并")
	}
	if action == "inspect" {
		if b.Phase != "review_wait" && b.Phase != "merge" {
			return domain.Fail("conflict", "PR 尚未确认")
		}
		return nil
	}
	if b.Phase != action {
		return domain.Fail("conflict", "交付操作不符合当前阶段")
	}
	switch action {
	case "test", "branch", "pr":
		return nil
	case "merge":
		if b.MergeIntentID == "" {
			return domain.Fail("conflict", "缺少独立合并授权")
		}
		var in domain.Intent
		if err := tx.Get("intent", b.MergeIntentID, &in); err != nil {
			return err
		}
		if in.CandidateID != g.CandidateID || in.Expected != g.Spec.Base || in.Desired != g.Spec.Head || in.PublicationMode != "github" || in.PullRequestNumber < 1 ||
			(in.State != "dispatching" && in.State != "unknown") {
			return domain.Fail("conflict", "固定合并授权已变化")
		}
		var c domain.Candidate
		if err := tx.Get("candidate", g.CandidateID, &c); err != nil {
			return err
		}
		var bound pullRequestBinding
		if err := tx.Get("pull_request", g.TaskID, &bound); err != nil {
			return err
		}
		if bound.Number != in.PullRequestNumber || bound.CandidateID != g.CandidateID || bound.Head != g.Spec.Head || bound.Desired != g.Spec.Head {
			return domain.Fail("conflict", "原 PR 绑定已变化")
		}
		if c.State != "landing" {
			return domain.Fail("conflict", "合并未获得现有落地门禁")
		}
		return nil
	default:
		return domain.Fail("invalid_input", "未知节点交付操作")
	}
}

// Explicit Owner test retry archives the accepted, stopped failure before
// issuing new authority. A lost HTTP acknowledgement may arrive after this
// transaction, when the old grant is no longer active. Only the immutable
// archived receipt can be acknowledged, with no state or authority changes.
// ReceiveNodeDelivery has already authenticated the original non-revoked node
// and normalized the receipt exactly as for its first submission.
func acknowledgeHistoricalTestReceipt(tx *store.Tx, r nodedelivery.Receipt) error {
	var prior nodeDeliveryBinding
	if err := tx.Get("node_delivery_history", r.Grant.DeliveryID, &prior); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Fail("forbidden", "节点交付回执身份不符")
		}
		return err
	}
	if !reflect.DeepEqual(prior.Grant, r.Grant) || prior.Phase != "failed" || prior.MergeIntentID != "" ||
		prior.LastReceipt == nil || prior.LastReceipt.Stage != "test_failed" || prior.LastReceipt.Evidence == nil ||
		!prior.LastReceipt.Evidence.Quiescent || prior.LastReceipt.PullRequest != nil ||
		!reflect.DeepEqual(*prior.LastReceipt, r) {
		return domain.Fail("forbidden", "节点历史交付回执不符")
	}
	return nil
}
