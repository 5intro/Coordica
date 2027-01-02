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

type fixedHandoffInput struct {
	Before      domain.Task
	Receipt     domain.FixedCandidateHandoff
	Publication fixedHandoffPublication
}

// HandoffFixedCandidate checks the real repository before creating a new
// authorization. The transactional part repeats every persisted fence. A
// duplicate accepted key returns the exact original result without new Git IO.
func (w *Integrator) HandoffFixedCandidate(ctx context.Context, a Actor, key, id string, in domain.FixedCandidateHandoffRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	action := "task.fixed_handoff." + id
	if raw, found, err := replayMutation(ctx, w.Service, a, key, action, in, nil); err != nil || found {
		return raw, err
	}
	if in.TargetNodeID == "" || !reasonValid(in.Reason) {
		return nil, domain.Fail("invalid_input", "请选择新主机并记录交接原因")
	}
	for _, raw := range []string{in.ExpectedCommit, in.ExpectedMain} {
		if _, err := gitops.ParseOID(raw); err != nil {
			return nil, domain.Fail("invalid_input", "需明确固定候选与主干提交")
		}
	}
	if !w.publicationMu.TryLock() {
		return nil, domain.Fail("conflict", "中心正在处理候选或发布，请稍后重新核对")
	}
	defer w.publicationMu.Unlock()
	var task domain.Task
	var candidate domain.Candidate
	var project domain.Project
	var publication fixedHandoffPublication
	err := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		var err error
		task, candidate, project, err = validateFixedHandoff(tx, id, in, w.Service.Now)
		if err != nil {
			return err
		}
		publication, err = fixedHandoffPublicationState(tx, task, candidate, project)
		return err
	})
	if err != nil {
		return nil, err
	}
	latest, err := w.Base(ctx)
	if err != nil {
		return nil, domain.Fail("repository_unavailable", "无法核对主干，保留原候选后重试")
	}
	confirmedMain := in.ExpectedCurrentMain
	if confirmedMain == "" {
		confirmedMain = candidate.Main
	}
	if latest != confirmedMain {
		return nil, domain.Fail("candidate_changed", "主干已经变化；保留原候选，须重新核对合入基线后交接")
	}
	if err = w.verifyFixedHandoffPR(ctx, task, candidate, project, latest, publication); err != nil {
		return nil, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	scope, err := gitops.NewScope(task.AllowedPaths, project.ProtectedPaths)
	if err != nil {
		return nil, err
	}
	if _, err = w.Git.CheckScope(ctx, w.repo(), gitops.OID(candidate.Main), gitops.OID(candidate.Commit), scope); err != nil {
		return nil, domain.Fail("candidate_changed", "固定候选完整性或授权范围校验失败，保留原成果")
	}
	// Build a fresh, independent checkout of the fixed candidate, never the
	// owner's real worktree. Capture its actual file-byte digest before grant.
	material, err := os.MkdirTemp(w.Service.Dir, "fixed-handoff-")
	if err != nil {
		return nil, domain.Fail("conflict", "无法建立独立交接校验工作区")
	}
	defer os.RemoveAll(material)
	bundlePath := filepath.Join(material, "input.bundle")
	workspace := filepath.Join(material, "work")
	if _, err = w.Git.CreateSnapshotBundle(ctx, w.repo(), gitops.OID(candidate.Commit), bundlePath); err != nil {
		return nil, domain.Fail("candidate_changed", "无法验证固定候选的完整代码材料")
	}
	if err = w.Git.CloneSnapshot(ctx, bundlePath, gitops.OID(candidate.Commit), workspace); err != nil {
		return nil, domain.Fail("candidate_changed", "固定候选工作区恢复失败")
	}
	digest, err := w.Git.MaterializedDigest(ctx, workspace, gitops.OID(candidate.Commit))
	if err != nil {
		return nil, domain.Fail("candidate_changed", "无法核对固定候选的实际文件内容")
	}
	return w.Service.mutate(ctx, a, key, action, in, func(tx *store.Tx) (any, error) {
		t, c, p, err := validateFixedHandoff(tx, id, in, w.Service.Now)
		if err != nil {
			return nil, err
		}
		if p.PolicyVersion != project.PolicyVersion || c.Commit != candidate.Commit || c.Main != candidate.Main {
			return nil, domain.Fail("candidate_changed", "交接期间候选或主干授权发生变化")
		}
		current, err := fixedHandoffPublicationState(tx, t, c, p)
		if err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(publication, current) {
			return nil, domain.Fail("candidate_changed", "交接期间原发布绑定发生变化")
		}
		before := t
		var source domain.Run
		if err = tx.Get("run", c.SourceRunID, &source); err != nil {
			return nil, err
		}
		t.DevelopmentNodeID = in.TargetNodeID
		t.CodexPilotNodeID = ""
		if t.ReviewNodeID == in.TargetNodeID {
			t.ReviewNodeID = ""
		}
		if t.MergeNodeID != "" && t.MergeNodeID != "center" {
			t.MergeNodeID = in.TargetNodeID
		}
		if err = validTaskRouting(tx, p, t); err != nil {
			return nil, err
		}
		if err = queueTaskPullReviewRevocations(tx, id); err != nil {
			return nil, err
		}
		if err = archiveFixedHandoffPublication(tx, c, publication); err != nil {
			return nil, err
		}
		// A not-yet-reviewed fixed candidate remains historically visible,
		// but its old execution authorization can no longer publish or approve.
		if c.State != "rejected" {
			if err = preserveInvalidatedDeliveryWitness(tx, c); err != nil {
				return nil, err
			}
			c.State = "invalidated"
			c.Version++
			if err = tx.Put("candidate", c.ID, c); err != nil {
				return nil, err
			}
		}
		if t.CurrentCandidateID != "" {
			if t.Repairs >= t.MaxRepairs {
				t.MaxRepairs++
			}
			t.Repairs++
		}
		t.CurrentCandidateID, t.State, t.HoldReason = "", "ready", "paused"
		t.AuthorizationVersion++
		t.Version++
		receipt := domain.FixedCandidateHandoff{ID: ID("handoff_"), TaskID: id, CandidateID: c.ID, CandidateVersion: c.Version, Commit: c.Commit, Main: c.Main, ConfirmedMain: confirmedMain, MaterializedDigest: digest, SourceRunID: c.SourceRunID, FromNodeID: source.NodeID, ToNodeID: in.TargetNodeID, AuthorizationVersion: t.AuthorizationVersion, ExtraRepair: in.ExtraRepair, Reason: in.Reason, At: w.Service.Now()}
		record := fixedHandoffInput{Before: before, Receipt: receipt, Publication: publication}
		if err = tx.Put("task_fixed_handoff", id+"_"+strconv.FormatInt(t.AuthorizationVersion, 10), record); err != nil {
			return nil, err
		}
		if err = tx.Put("task_fixed_handoff_input", id, record); err != nil {
			return nil, err
		}
		if err = tx.Put("task", id, t); err != nil {
			return nil, err
		}
		return t, w.Service.audit(tx, a, "task.fixed_handoff", id, receipt.FromNodeID+" -> "+receipt.ToNodeID+"; "+c.ID+"; "+in.Reason)
	})
}

// Only a fixed stopped candidate can cross a node boundary. In-flight
// delivery, publication and scope continuation are fenced.
func validateFixedHandoff(tx *store.Tx, id string, in domain.FixedCandidateHandoffRequest, now func() time.Time) (domain.Task, domain.Candidate, domain.Project, error) {
	var t domain.Task
	var c domain.Candidate
	var p domain.Project
	fail := func(err error) (domain.Task, domain.Candidate, domain.Project, error) { return t, c, p, err }
	if err := tx.Get("task", id, &t); err != nil {
		return fail(err)
	}
	if err := version(t.Version, in.ExpectedVersion); err != nil {
		return fail(err)
	}
	if deliveryHolding(t) {
		return fail(domain.Fail("conflict", "原业务交付快照待核实；不能使用旧候选交接或增加修复次数"))
	}
	if domain.TaskFinished(t) || t.CurrentRunID != "" || t.ReservedSeconds != 0 || t.Verification != nil || t.ScopeContinuation != nil || t.ApprovedVersion == 0 || (t.HoldReason != "" && t.HoldReason != "paused" && t.HoldReason != "human_decision") {
		return fail(domain.Fail("conflict", "旧执行必须停止并保留原候选"))
	}
	if err := requireQuiescence(tx, t.ID); err != nil {
		return fail(err)
	}
	if err := baselineGate(tx, nil, false); err != nil {
		return fail(err)
	}
	if err := goalGate(tx, &t, false); err != nil {
		return fail(err)
	}
	var err error
	p, err = getProject(tx)
	if err != nil {
		return fail(err)
	}
	if err = tx.Get("candidate", in.CandidateID, &c); err != nil {
		return fail(err)
	}
	if c.Version != in.CandidateVersion || c.Commit != in.ExpectedCommit || c.Main != in.ExpectedMain {
		return fail(domain.Fail("candidate_changed", "固定候选已变化"))
	}
	if err = fixedHandoffSource(tx, t, p, c, false); err != nil {
		return fail(err)
	}
	if _, err = fixedHandoffPublicationState(tx, t, c, p); err != nil {
		return fail(err)
	}
	if t.CurrentCandidateID != c.ID {
		if t.CurrentCandidateID != "" || t.State != "ready" || t.Repairs == 0 {
			return fail(domain.Fail("conflict", "任务当前候选不符"))
		}
		selected, err := implementationRepairCandidate(tx, t, p)
		if err != nil {
			return fail(err)
		}
		if selected == nil || selected.ID != c.ID {
			return fail(domain.Fail("candidate_changed", "待修复候选已变化"))
		}
	}
	exhausted := t.CurrentCandidateID != "" && t.Repairs >= t.MaxRepairs
	if in.ExtraRepair != exhausted || exhausted && t.MaxRepairs >= domain.MaxOwnerTaskRepairs {
		return fail(domain.Fail("conflict", "须明确批准额外一次有限修复额度"))
	}
	var node domain.Node
	if err = tx.Get("node", in.TargetNodeID, &node); err != nil {
		return fail(err)
	}
	settings, err := automation(tx)
	if err != nil {
		return fail(err)
	}
	_, _, valid := taskExecution(node, t.Tool, settings)
	if node.FixedHandoffVersion != domain.FixedHandoffVersion || node.Revoked || node.Draining || node.DisabledNewWork || !valid || !nodeAllows(node, t.Tool, "implement") || !available(node.Capabilities, t.Tool) || !executionPreflightReady(node, t.Tool, "implement") || !nodeDeliveryEligible(p, node) {
		return fail(domain.Fail("conflict", "目标主机未满足执行能力或交付授权"))
	}
	age := now().Sub(node.LastSeen)
	if age < 0 || age > 30*time.Second {
		return fail(domain.Fail("conflict", "目标主机未在线"))
	}
	var source domain.Run
	if err = tx.Get("run", c.SourceRunID, &source); err != nil {
		return fail(err)
	}
	if in.TargetNodeID == source.NodeID {
		return fail(domain.Fail("invalid_input", "请选择不同的执行节点"))
	}
	intents, err := store.List[domain.Intent](tx, "intent")
	if err != nil {
		return fail(err)
	}
	for _, intent := range intents {
		if intent.CandidateID == c.ID && (intent.State == "dispatching" || intent.State == "unknown") {
			return fail(domain.Fail("conflict", "原候选存在尚未核对的发布或合并"))
		}
	}
	return t, c, p, nil
}

func handoffRepairCandidate(tx *store.Tx, t domain.Task, p domain.Project) (*domain.Candidate, error) {
	var record fixedHandoffInput
	if err := tx.Get("task_fixed_handoff_input", t.ID, &record); errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	r, b := record.Receipt, record.Before
	if r.AuthorizationVersion != t.AuthorizationVersion {
		return nil, nil
	}
	if b.ID != t.ID || r.ToNodeID != t.DevelopmentNodeID || b.GoalVersion != t.GoalVersion || b.GoalAuthorizationVersion != t.GoalAuthorizationVersion || b.BaselineVersion != t.BaselineVersion || b.BaselineDigest != t.BaselineDigest || b.Acceptance != t.Acceptance || !sameStrings(b.AllowedPaths, t.AllowedPaths) || !maps.Equal(b.RequirementRevisions, t.RequirementRevisions) {
		return nil, domain.Fail("authorization_changed", "固定交接授权已变化")
	}
	var c domain.Candidate
	if err := tx.Get("candidate", r.CandidateID, &c); err != nil {
		return nil, err
	}
	if c.Version != r.CandidateVersion || c.Commit != r.Commit || c.Main != r.Main || c.SourceRunID != r.SourceRunID {
		return nil, domain.Fail("candidate_changed", "交接候选已变化")
	}
	if err := fixedHandoffSource(tx, b, p, c, true); err != nil {
		return nil, err
	}
	return &c, nil
}

// A source with no review yet still has an authentic completed implementation.
// Rejected sources use the existing strict review-specific validator; invalidated
// sources are accepted only when reading an already committed handoff receipt.
func fixedHandoffSource(tx *store.Tx, t domain.Task, p domain.Project, c domain.Candidate, recorded bool) error {
	if c.State == "rejected" {
		return rejectedRepairSource(tx, t, p, c)
	}
	if (c.State != "reviewing" && c.State != "ready_to_land" && c.State != "prechecking" && c.State != "validating" && !(recorded && c.State == "invalidated")) || c.TaskID != t.ID ||
		c.AuthorizationVersion != t.AuthorizationVersion || c.PolicyVersion != p.PolicyVersion || c.BaselineVersion != t.BaselineVersion || c.BaselineDigest != t.BaselineDigest {
		return domain.Fail("authorization_changed", "固定候选不在可交接授权版本")
	}
	if !recorded && t.CurrentCandidateID != c.ID {
		return domain.Fail("candidate_changed", "非当前固定候选")
	}
	for _, oid := range []string{c.Commit, c.Main, c.Head} {
		if _, err := gitops.ParseOID(oid); err != nil {
			return domain.Fail("candidate_changed", "候选尚未固定")
		}
	}
	var source domain.Run
	if err := tx.Get("run", c.SourceRunID, &source); err != nil {
		return err
	}
	if source.TaskID != t.ID || source.Kind != "implement" || source.State != "succeeded" || !source.Quiescent || source.FinishedAt == nil ||
		source.AuthorizationVersion != c.AuthorizationVersion || source.PolicyVersion != c.PolicyVersion || source.Head != c.Head ||
		source.GoalVersion != t.GoalVersion || source.GoalAuthorizationVersion != t.GoalAuthorizationVersion || source.BaselineVersion != t.BaselineVersion || source.BaselineDigest != t.BaselineDigest || !maps.Equal(source.RequirementRevisions, t.RequirementRevisions) {
		return domain.Fail("conflict", "固定候选需要真实完成且确认停止的源执行")
	}
	return nil
}

// Preview is a read-only repository observation. It cannot create a handoff,
// change a scope, approve a task or acquire an execution lease.
func (w *Integrator) PreviewFixedHandoff(ctx context.Context, a Actor, id string, in domain.FixedCandidateHandoffRequest) (domain.FixedHandoffPreview, error) {
	var out domain.FixedHandoffPreview
	if err := owner(a); err != nil {
		return out, err
	}
	var t domain.Task
	var c domain.Candidate
	var p domain.Project
	err := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		if err := tx.Get("task", id, &t); err != nil {
			return err
		}
		if err := version(t.Version, in.ExpectedVersion); err != nil {
			return err
		}
		if err := tx.Get("candidate", in.CandidateID, &c); err != nil {
			return err
		}
		if c.TaskID != id || c.Version != in.CandidateVersion || c.Commit != in.ExpectedCommit || c.Main != in.ExpectedMain {
			return domain.Fail("candidate_changed", "固定候选已变化")
		}
		var err error
		p, err = getProject(tx)
		if err != nil {
			return err
		}
		return fixedHandoffSource(tx, t, p, c, false)
	})
	if err != nil {
		return out, err
	}
	latest, err := w.Base(ctx)
	if err != nil {
		return out, domain.Fail("repository_unavailable", "无法核对当前主干，保留原候选")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	scope, err := gitops.NewScope(t.AllowedPaths, p.ProtectedPaths)
	if err != nil {
		return out, err
	}
	diff, err := w.Git.CheckScope(ctx, w.repo(), gitops.OID(c.Main), gitops.OID(c.Commit), scope)
	if err != nil {
		return out, domain.Fail("candidate_changed", "固定候选的范围或内容校验失败")
	}
	out = domain.FixedHandoffPreview{CandidateID: c.ID, CandidateVersion: c.Version, TaskVersion: t.Version, CurrentMain: latest, CandidateMain: c.Main, Commit: c.Commit, Paths: []string{}}
	seen := map[string]bool{}
	for _, change := range diff.Changes {
		for _, path := range change.Paths() {
			if !seen[path] {
				seen[path] = true
				out.Paths = append(out.Paths, path)
			}
		}
	}
	if len(out.Paths) > 4096 {
		return domain.FixedHandoffPreview{}, domain.Fail("context_limit", "交接文件数超过预览容量，需 Owner 核对原候选")
	}
	return out, nil
}
