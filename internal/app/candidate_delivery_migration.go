package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

const candidateMigrationKind = "candidate_delivery_migration"

// Preserve complete prior records, including review receipts and approved
// commit, before clearing current approval. One task-wide durable marker
// prevents even a later rebuilt candidate from falling back to direct Git.
type candidateMigrationRecord struct {
	Receipt           domain.CandidateDeliveryMigrationReceipt
	BeforeCandidate   domain.Candidate
	BeforeTask        domain.Task
	OldPublication    *domain.PublicationPolicy
	ProjectID         string
	RepositoryURL     string
	TargetBranch      string
	PolicyVersion     int64
	TestPolicyVersion int64
	Reason            string
	OwnerID           string
}

func readCandidateMigration(tx *store.Tx, taskID string) (candidateMigrationRecord, bool, error) {
	var m candidateMigrationRecord
	err := tx.Get(candidateMigrationKind, taskID, &m)
	if errors.Is(err, domain.ErrNotFound) {
		return m, false, nil
	}
	return m, err == nil, err
}
func candidatePublicationMigrationRecorded(tx *store.Tx, candidateID string) (bool, error) {
	var c domain.Candidate
	if err := tx.Get("candidate", candidateID, &c); err != nil {
		return false, err
	}
	_, found, err := readCandidateMigration(tx, c.TaskID)
	return found, err
}
func candidatePublicationHeld(tx *store.Tx, p domain.Project, c domain.Candidate) (bool, error) {
	if p.Publication != nil && p.Publication.Mode == "review_only" {
		return true, nil
	}
	_, found, err := readCandidateMigration(tx, c.TaskID)
	return found, err
}
func reviewOnlyCandidate(t *domain.Task, c *domain.Candidate) {
	c.State = "review_only"
	c.ApprovedCommit = ""
	c.Detail = "审查及检查已保留；当前交付仅审查，不允许自动发布。迁移后的正式合并需要新的独立授权。"
	t.HoldReason = "paused"
}

// Actual publication permission comes solely from a current migration record,
// never from the old project/approval. A stale or withdrawn record is locked
// to review-only, not silently allowed back into direct Git publication.
func effectiveCandidatePublication(tx *store.Tx, p domain.Project, c domain.Candidate) (domain.Project, error) {
	m, found, err := readCandidateMigration(tx, c.TaskID)
	if err != nil || !found {
		return p, err
	}
	effective := p
	effective.Publication = &domain.PublicationPolicy{Mode: "review_only"}
	r := m.Receipt
	if r.State != "active" || p.ID != m.ProjectID || p.RepositoryURL != m.RepositoryURL || p.TargetBranch != m.TargetBranch || p.PolicyVersion != m.PolicyVersion || p.TestPolicyVersion != m.TestPolicyVersion || !reflect.DeepEqual(p.Publication, m.OldPublication) || r.CandidateID != c.ID || r.Commit != c.Commit || r.Main != c.Main || r.SourceRunID != c.SourceRunID || c.AuthorizationVersion != m.BeforeCandidate.AuthorizationVersion || c.PolicyVersion != m.BeforeCandidate.PolicyVersion || c.Base != m.BeforeCandidate.Base || c.Head != m.BeforeCandidate.Head || c.BaselineVersion != m.BeforeCandidate.BaselineVersion || c.BaselineDigest != m.BeforeCandidate.BaselineDigest {
		return effective, nil
	}
	var t domain.Task
	if err = tx.Get("task", c.TaskID, &t); err != nil {
		return effective, err
	}
	if t.AuthorizationVersion != m.BeforeTask.AuthorizationVersion || t.DevelopmentNodeID != m.BeforeTask.DevelopmentNodeID || t.WorkShareID != m.BeforeTask.WorkShareID || t.ReviewNodeID != m.BeforeTask.ReviewNodeID || t.MergeNodeID != m.BeforeTask.MergeNodeID || !reflect.DeepEqual(t.AllowedPaths, m.BeforeTask.AllowedPaths) || t.GoalVersion != m.BeforeTask.GoalVersion || t.GoalAuthorizationVersion != m.BeforeTask.GoalAuthorizationVersion || t.BaselineVersion != m.BeforeTask.BaselineVersion || t.BaselineDigest != m.BeforeTask.BaselineDigest || !maps.Equal(t.RequirementRevisions, m.BeforeTask.RequirementRevisions) {
		return effective, nil
	}
	node, err := developmentNode(tx, t)
	if err != nil {
		return effective, err
	}
	if node != "" && node != r.NodeID {
		return effective, nil
	}
	// Revalidate the trusted source every time; candidate IDs cannot silently
	// be reused if a source/authority or stop receipt drifts.
	var source domain.Run
	if err = tx.Get("run", r.SourceRunID, &source); err != nil {
		return effective, err
	}
	if source.NodeID != r.NodeID || source.TaskID != t.ID || source.Kind != "implement" || source.State != "succeeded" || !source.Quiescent || source.FinishedAt == nil || !candidateSourceBaseMatches(tx, source, c) || source.Head != c.Head || source.AuthorizationVersion != c.AuthorizationVersion || source.PolicyVersion != c.PolicyVersion || source.GoalVersion != t.GoalVersion || source.GoalAuthorizationVersion != t.GoalAuthorizationVersion || source.BaselineVersion != t.BaselineVersion || source.BaselineDigest != t.BaselineDigest || !maps.Equal(source.RequirementRevisions, t.RequirementRevisions) {
		return effective, nil
	}
	effective.Publication = &r.Policy
	return effective, nil
}

// Any uncertain external action blocks migration/reversal, including a prior
// delivery grant that might have been lost in transit before its receipt.
func candidateMigrationQuiet(tx *store.Tx, t domain.Task, c domain.Candidate) error {
	if t.CurrentRunID != "" || t.ReservedSeconds != 0 || t.ScopeContinuation != nil || t.Verification != nil {
		return domain.Fail("conflict", "原执行未停止或仍有待处理授权")
	}
	if err := requireQuiescence(tx, t.ID); err != nil {
		return err
	}
	if c.PullRequest != nil || c.NodeDelivery != nil {
		return domain.Fail("conflict", "已有远端交付记录，不能无损回退或迁移")
	}
	for _, kind := range []string{"pull_request", "node_delivery"} {
		var raw json.RawMessage
		if err := tx.Get(kind, t.ID, &raw); err == nil {
			return domain.Fail("conflict", "已有分支、PR 或节点交付授权，须人工核对")
		} else if !errors.Is(err, domain.ErrNotFound) {
			return err
		}
	}
	intents, err := store.List[domain.Intent](tx, "intent")
	if err != nil {
		return err
	}
	for _, i := range intents {
		var prior domain.Candidate
		if err = tx.Get("candidate", i.CandidateID, &prior); err != nil {
			return err
		}
		if prior.TaskID == t.ID {
			return domain.Fail("conflict", "原任务存在发布意图，不能推断无远端写入")
		}
	}
	rev, err := fixedHandoffReviewPending(tx, t.ID)
	if err != nil {
		return err
	}
	if rev {
		return domain.Fail("conflict", "待核对评审发布状态")
	}
	history, err := store.List[nodeDeliveryBinding](tx, "node_delivery_history")
	if err != nil {
		return err
	}
	for _, b := range history {
		if b.Grant.TaskID == t.ID {
			return domain.Fail("conflict", "历史节点交付曾被授权，须人工核对")
		}
	}
	return nil
}

func candidateMigrationView(tx *store.Tx, id string, policy domain.PublicationPolicy, adapter bool) (domain.CandidateDeliveryMigrationPreview, domain.Task, domain.Candidate, domain.Project, candidateMigrationRecord, error) {
	out := domain.CandidateDeliveryMigrationPreview{CandidateID: id, Policy: policy, State: "none", RequiresPublicationApproval: true}
	var t domain.Task
	var c domain.Candidate
	var p domain.Project
	var m candidateMigrationRecord
	var err error
	if err = tx.Get("candidate", id, &c); err != nil {
		return out, t, c, p, m, err
	}
	if err = tx.Get("task", c.TaskID, &t); err != nil {
		return out, t, c, p, m, err
	}
	if p, err = getProject(tx); err != nil {
		return out, t, c, p, m, err
	}
	out.TaskID, out.Commit, out.Main, out.SourceRunID = t.ID, c.Commit, c.Main, c.SourceRunID
	out.CandidateVersion, out.TaskVersion, out.ProjectVersion = c.Version, t.Version, p.Version
	var found bool
	if m, found, err = readCandidateMigration(tx, t.ID); err != nil {
		return out, t, c, p, m, err
	}
	if found {
		out.MigrationVersion, out.State = m.Receipt.MigrationVersion, m.Receipt.State
	}
	var source domain.Run
	if err = tx.Get("run", c.SourceRunID, &source); err != nil {
		return out, t, c, p, m, err
	}
	out.NodeID = source.NodeID
	why := func() error {
		if deliveryHolding(t) {
			return domain.Fail("conflict", "原业务交付快照待核实；不能迁移旧候选交付方式")
		}
		if policy.Mode != "github" || policy.DeliveryMode != "node_center_merge" {
			return domain.Fail("invalid_input", "仅支持原节点 PR、Center 不自动合并的 GitHub 策略")
		}
		target := p
		target.Publication = &policy
		if err := domain.ValidatePublication(target); err != nil {
			return err
		}
		if t.State != "awaiting_integration" || t.CurrentCandidateID != c.ID || t.ApprovedVersion == 0 || t.HoldReason != "" && t.HoldReason != "paused" || c.State != "reviewing" && c.State != "ready_to_land" && c.State != "review_only" {
			return domain.Fail("conflict", "仅可迁移已批准、固定、静止的当前候选")
		}
		if err := baselineGate(tx, &t, false); err != nil {
			return err
		}
		if err := goalGate(tx, &t, false); err != nil {
			return err
		}
		check := c
		if check.State == "review_only" {
			check.State = "ready_to_land"
		}
		if err := fixedHandoffSource(tx, t, p, check, false); err != nil {
			return err
		}
		if err := candidateMigrationQuiet(tx, t, c); err != nil {
			return err
		}
		if found && m.Receipt.State == "active" {
			if m.Receipt.CandidateID == c.ID && m.Receipt.Commit == c.Commit && reflect.DeepEqual(policy, m.Receipt.Policy) {
				out.CanRollback = true
			}
			return domain.Fail("conflict", "已有迁移授权；仅在未发出交付授权时允许撤回")
		}
		if found && m.Receipt.CandidateID != c.ID {
			return domain.Fail("conflict", "旧迁移候选与当前候选不一致，须人工核对")
		}
		if waiting, err := unresolvedDirectPublication(tx); err != nil {
			return err
		} else if waiting {
			return domain.Fail("conflict", "另一个远端写入意图结果未知，先核对原意图再迁移")
		}
		if domain.GitHubPublication(p) {
			return domain.Fail("conflict", "现阶段仅支持无远端绑定的直接 Git 或仅审查候选")
		}
		if t.MergeNodeID != "" && t.MergeNodeID != "center" {
			return domain.Fail("conflict", "原合并责任不支持 Center 保留最终合并权")
		}
		var n domain.Node
		if err := tx.Get("node", source.NodeID, &n); err != nil {
			return err
		}
		if n.Revoked || n.LocalCenter || n.DisabledNewWork || n.Draining || !nodeDeliveryEligible(target, n) {
			return domain.Fail("conflict", "原开发节点缺少兼容 PR 交付能力或已撤销；不改派")
		}
		dev, err := developmentNode(tx, t)
		if err != nil {
			return err
		}
		if dev != "" && dev != source.NodeID || t.ReviewNodeID == source.NodeID {
			return domain.Fail("conflict", "原开发职责或独立复核节点不匹配")
		}
		if !adapter {
			return domain.Fail("conflict", "中心 GitHub 只读适配未配置，不能核对原机 PR")
		}
		out.CanMigrate = true
		return nil
	}()
	if why != nil {
		if !isContinuousDomainError(why) {
			return out, t, c, p, m, why
		}
		out.Reason = why.Error()
	} else {
		out.Reason = "原固定代码保留；原节点自测与 PR，必须重新复审，原批准不授予发布权"
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return out, t, c, p, m, err
	}
	out.Digest = Hash(string(raw))
	return out, t, c, p, m, nil
}
func (w *Integrator) PreviewCandidateDeliveryMigration(ctx context.Context, a Actor, id string, in domain.CandidateDeliveryMigrationPreviewRequest) (domain.CandidateDeliveryMigrationPreview, error) {
	var out domain.CandidateDeliveryMigrationPreview
	if err := owner(a); err != nil {
		return out, err
	}
	err := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		var err error
		out, _, _, _, _, err = candidateMigrationView(tx, id, in.Policy, w.PullRequests != nil)
		return err
	})
	return out, err
}
func (w *Integrator) MigrateCandidateDelivery(ctx context.Context, a Actor, key, id string, in domain.CandidateDeliveryMigrationRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if !reasonValid(in.Reason) || in.ExpectedDigest == "" || in.Action != "migrate" && in.Action != "rollback" {
		return nil, domain.Fail("invalid_input", "需要明确版本预览、迁移操作及原因")
	}
	action := "candidate.delivery_migration." + id
	if raw, found, err := replayMutation(ctx, w.Service, a, key, action, in, nil); err != nil || found {
		return raw, err
	}
	if !w.publicationMu.TryLock() {
		return nil, domain.Fail("conflict", "中心正在处理发布，请重新核对")
	}
	defer w.publicationMu.Unlock()
	var out domain.CandidateDeliveryMigrationPreview
	var t domain.Task
	var c domain.Candidate
	var p domain.Project
	check := func(tx *store.Tx) error {
		var err error
		out, t, c, p, _, err = candidateMigrationView(tx, id, in.Policy, w.PullRequests != nil)
		if err != nil {
			return err
		}
		if out.Digest != in.ExpectedDigest || in.Action == "migrate" && !out.CanMigrate || in.Action == "rollback" && !out.CanRollback {
			return domain.Fail("conflict", "预览已变化或操作不可用："+out.Reason)
		}
		return nil
	}
	if err := w.Service.DB.View(ctx, check); err != nil {
		return nil, err
	}
	digest := ""
	if in.Action == "migrate" {
		main, err := w.Base(ctx)
		if err != nil || main != c.Main {
			return nil, domain.Fail("candidate_changed", "主干无法核对或已变化；保留原候选")
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		scope, err := gitops.NewScope(t.AllowedPaths, p.ProtectedPaths)
		if err != nil {
			return nil, err
		}
		if _, err = w.Git.CheckScope(ctx, w.repo(), gitops.OID(c.Main), gitops.OID(c.Commit), scope); err != nil {
			return nil, domain.Fail("candidate_changed", "固定候选范围或材料无法校验")
		}
		path, err := os.MkdirTemp(w.Service.Dir, "migration-material-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(path)
		bundle, work := filepath.Join(path, "snapshot.bundle"), filepath.Join(path, "work")
		if _, err = w.Git.CreateSnapshotBundle(ctx, w.repo(), gitops.OID(c.Commit), bundle); err != nil {
			return nil, err
		}
		if err = w.Git.CloneSnapshot(ctx, bundle, gitops.OID(c.Commit), work); err != nil {
			return nil, err
		}
		if digest, err = w.Git.MaterializedDigest(ctx, work, gitops.OID(c.Commit)); err != nil {
			return nil, err
		}
	}
	return w.Service.mutate(ctx, a, key, action, in, func(tx *store.Tx) (any, error) {
		if err := check(tx); err != nil {
			return nil, err
		}
		m, _, err := readCandidateMigration(tx, t.ID)
		if err != nil {
			return nil, err
		}
		if in.Action == "migrate" {
			m = candidateMigrationRecord{BeforeCandidate: c, BeforeTask: t, OldPublication: p.Publication, ProjectID: p.ID, RepositoryURL: p.RepositoryURL, TargetBranch: p.TargetBranch, PolicyVersion: p.PolicyVersion, TestPolicyVersion: p.TestPolicyVersion, Receipt: domain.CandidateDeliveryMigrationReceipt{CandidateID: c.ID, TaskID: t.ID, Commit: c.Commit, Main: c.Main, SourceRunID: c.SourceRunID, NodeID: out.NodeID, MigrationVersion: out.MigrationVersion + 1, State: "active", Policy: in.Policy, MaterializedDigest: digest, RequiresPublicationApproval: true, OriginalPolicy: p.Publication}}
			c.Review = nil
			c.ApprovedCommit = ""
			c.State = "reviewing"
			c.Detail = "迁移后须原机自检及 PR、独立复审；原批准不授予发布权"
			t.HoldReason = ""
		} else {
			m.Receipt.MigrationVersion++
			m.Receipt.State = "rolled_back"
			reviewOnlyCandidate(&t, &c)
		}
		m.Reason, m.OwnerID = in.Reason, a.ID
		c.Version++
		t.Version++
		if err = tx.Put(candidateMigrationKind+"_history", t.ID+"_"+strconv.FormatInt(m.Receipt.MigrationVersion, 10), m); err != nil {
			return nil, err
		}
		if err = tx.Put(candidateMigrationKind, t.ID, m); err != nil {
			return nil, err
		}
		if err = tx.Put("candidate", c.ID, c); err != nil {
			return nil, err
		}
		if err = tx.Put("task", t.ID, t); err != nil {
			return nil, err
		}
		return m.Receipt, w.Service.audit(tx, a, "candidate.delivery_migration."+in.Action, c.ID, in.Reason)
	})
}

// Migrated candidates never enter the legacy publication writer. Only the
// member's bounded delivery grant may create the branch/PR; Center can
// observe that exact binding without posting a success status or merging.
func (w *Integrator) syncMigratedCandidatePR(ctx context.Context, c domain.Candidate, force bool) (domain.Candidate, bool, error) {
	var handled, due bool
	var p domain.Project
	var t domain.Task
	var b pullRequestBinding
	err := w.Service.DB.Update(ctx, func(tx *store.Tx) error {
		_, found, err := readCandidateMigration(tx, c.TaskID)
		if err != nil || !found {
			return err
		}
		handled = true
		if pending, err := unresolvedDirectPublication(tx); err != nil {
			return err
		} else if pending {
			return nil
		}
		if err = tx.Get("candidate", c.ID, &c); err != nil {
			return err
		}
		if p, err = getProject(tx); err != nil {
			return err
		}
		if p, err = effectiveCandidatePublication(tx, p, c); err != nil {
			return err
		}
		if !domain.NodeCenterFinalMerge(p) {
			return nil
		}
		if err = tx.Get("task", c.TaskID, &t); err != nil {
			return err
		}
		if t.CurrentCandidateID != c.ID || c.Commit == "" {
			return nil
		}
		if err = tx.Get("pull_request", t.ID, &b); errors.Is(err, domain.ErrNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		if b.Number <= 0 || b.CandidateID != c.ID || b.Head != c.Commit || b.Desired != c.Commit || b.Branch != "coordica/"+t.ID || !force && b.NextSync.After(w.Service.Now()) {
			return nil
		}
		b.NextSync = w.Service.Now().Add(30 * time.Second)
		due = true
		return tx.Put("pull_request", t.ID, b)
	})
	if err != nil || !due {
		return c, handled, err
	}
	if w.PullRequests == nil {
		return c, true, w.recordPullError(ctx, c, "中心 GitHub 适配不可用；保留原 PR 仅待核对")
	}
	bounded, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	facts, err := w.PullRequests.Inspect(bounded, pullSpec(p, t, c, b))
	if err != nil {
		return c, true, w.recordPullError(ctx, c, "迁移 PR 只读核对失败")
	}
	if facts.Number == b.Number && facts.Branch == b.Branch && facts.Head == c.Commit && facts.State == "merged" && facts.MergeCommit != "" {
		// This migration has no Center final-merge grant. A remote merged PR
		// is an observation, not permission to mark the task integrated.
		return c, true, w.recordPullError(ctx, c, "已观察到原迁移 PR 在 GitHub 合并；当前版本没有迁移后的最终合并授权，不能自动确认为已集成。保留原候选，需 Owner 核对")
	}
	if facts.Number != b.Number || facts.Branch != b.Branch || facts.Head != c.Commit || facts.Base != c.Main || facts.State != "open" || facts.MergeCommit != "" {
		return c, true, w.recordPullError(ctx, c, "迁移 PR 头、主干或状态已变化；保留原候选，需 Owner 核对")
	}
	facts.MergeReady = false
	facts.SyncedAt = w.Service.Now()
	err = w.Service.DB.Update(ctx, func(tx *store.Tx) error {
		var current domain.Candidate
		if err := tx.Get("candidate", c.ID, &current); err != nil {
			return err
		}
		project, err := getProject(tx)
		if err != nil {
			return err
		}
		effective, err := effectiveCandidatePublication(tx, project, current)
		if err != nil {
			return err
		}
		if !domain.NodeCenterFinalMerge(effective) || !reflect.DeepEqual(p.Publication, effective.Publication) || current.Commit != c.Commit || current.Main != c.Main {
			return nil
		}
		var binding pullRequestBinding
		if err = tx.Get("pull_request", current.TaskID, &binding); err != nil {
			return err
		}
		if binding.Number != b.Number || binding.Head != b.Head || binding.Branch != b.Branch || binding.CandidateID != current.ID || binding.Desired != current.Commit {
			return nil
		}
		current.PullRequest = &facts
		current.Version++
		c = current
		return tx.Put("candidate", current.ID, current)
	})
	return c, true, err
}

func (w *Integrator) holdReviewOnlyCandidate(ctx context.Context, c domain.Candidate) (bool, error) {
	var held bool
	err := w.Service.DB.Update(ctx, func(tx *store.Tx) error {
		var current domain.Candidate
		if err := tx.Get("candidate", c.ID, &current); err != nil {
			return err
		}
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		held, err = candidatePublicationHeld(tx, p, current)
		if err != nil || !held {
			return err
		}
		var t domain.Task
		if err = tx.Get("task", current.TaskID, &t); err != nil {
			return err
		}
		if current.State != "ready_to_land" || t.CurrentCandidateID != current.ID || t.CurrentRunID != "" || t.HoldReason != "" {
			return nil
		}
		if err = requireQuiescence(tx, t.ID); err != nil {
			return err
		}
		reviewOnlyCandidate(&t, &current)
		current.Version++
		t.Version++
		if err = tx.Put("candidate", current.ID, current); err != nil {
			return err
		}
		return tx.Put("task", t.ID, t)
	})
	return held, err
}

// A legacy direct publication intent with unknown outcome fences migrated
// PR operations too. Receipt settlement remains allowed to drain an older
// operation; authorization of additional remote operations does not.
func unresolvedDirectPublication(tx *store.Tx) (bool, error) {
	intents, err := store.List[domain.Intent](tx, "intent")
	if err != nil {
		return false, err
	}
	for _, in := range intents {
		if in.PublicationMode != "github" && (in.State == "dispatching" || in.State == "unknown") {
			return true, nil
		}
	}
	return false, nil
}

// The reverse fence is transactional with the direct landing intent. Once a
// member advances to the branch/PR phase, the member may already have made an
// external write even before acknowledgement. Do not overlap another writer.
func migratedRemotePhasePending(tx *store.Tx) (bool, error) {
	bindings, err := store.List[nodeDeliveryBinding](tx, "node_delivery")
	if err != nil {
		return false, err
	}
	for _, b := range bindings {
		if b.Phase != "branch" && b.Phase != "pr" {
			continue
		}
		if _, found, err := readCandidateMigration(tx, b.Grant.TaskID); err != nil {
			return false, err
		} else if found {
			return true, nil
		}
	}
	return false, nil
}
