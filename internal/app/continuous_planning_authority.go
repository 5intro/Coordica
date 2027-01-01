package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"coordica/internal/domain"
	"coordica/internal/store"
)

const continuousPlanningAuthorizationKind = "continuous_planning_authorization"

func continuousPlanningGrants(tx *store.Tx) ([]domain.ContinuousPlanningAuthorization, error) {
	return store.List[domain.ContinuousPlanningAuthorization](tx, continuousPlanningAuthorizationKind)
}

func approvedContinuousGoal(tx *store.Tx) (domain.PlanningDocument, error) {
	d, err := goalDocument(tx)
	if err != nil {
		return d, err
	}
	if d.Version == 0 || d.AuthorizationVersion == 0 || d.Status != "admitted" ||
		d.ApprovedVersion != d.Version || d.ApprovedAuthorizationVersion != d.AuthorizationVersion ||
		d.AdmittedDocumentVersion != d.Version || d.AdmittedAuthorizationVersion != d.AuthorizationVersion ||
		len(documentMissing(d)) != 0 {
		return d, domain.Fail("planning_goal_changed", "需要已批准并准入的当前目标")
	}
	return d, nil
}

func continuousPlanningFacts(tx *store.Tx, shareID string, requirementIDs, paths, predecessorIDs []string) (domain.ContinuousPlanningAuthorization, error) {
	out, d, err := continuousPlanningBinding(tx, shareID)
	if err != nil {
		return out, err
	}
	err = continuousPlanningScope(tx, &out, d, requirementIDs, paths, predecessorIDs)
	return out, err
}

// Check identities before reading downstream scope. A goal or baseline
// revision must not be mistaken for an unrelated changed predecessor.
func continuousPlanningBinding(tx *store.Tx, shareID string) (domain.ContinuousPlanningAuthorization, domain.PlanningDocument, error) {
	out := domain.ContinuousPlanningAuthorization{WorkShareID: shareID}
	var d domain.PlanningDocument
	p, err := getProject(tx)
	if err != nil {
		return out, d, err
	}
	out.ProjectID, out.PolicyVersion, out.TestPolicyVersion = p.ID, p.PolicyVersion, p.TestPolicyVersion
	d, err = approvedContinuousGoal(tx)
	if err != nil {
		return out, d, err
	}
	out.GoalVersion, out.GoalAuthorizationVersion = d.Version, d.AuthorizationVersion
	if err = baselineGate(tx, nil, false); err != nil {
		var problem *domain.Error
		if !errors.As(err, &problem) {
			return out, d, err
		}
		return out, d, domain.Fail("planning_baseline_changed", "共享基线尚未确认或已变化")
	}
	b, err := initialization(tx)
	if err != nil {
		return out, d, err
	}
	out.BaselineVersion, out.BaselineDigest = b.ApprovedVersion, b.ApprovedDigest
	var sh domain.WorkShare
	if err = tx.Get("work_share", shareID, &sh); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return out, d, domain.Fail("planning_share_changed", "原工作份额已不存在")
		}
		return out, d, err
	}
	out.WorkShareVersion, out.NodeID = sh.Version, sh.NodeID
	if !sh.Confirmed || sh.NodeID == "" {
		return out, d, domain.Fail("planning_share_unbound", "工作份额未确认原主责节点")
	}
	var n domain.Node
	if err = tx.Get("node", sh.NodeID, &n); err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			return out, d, err
		}
		return out, d, domain.Fail("planning_node_revoked", "原主责节点未配对或已撤销")
	}
	if n.Revoked {
		return out, d, domain.Fail("planning_node_revoked", "原主责节点已撤销")
	}
	return out, d, nil
}

func continuousPlanningScope(tx *store.Tx, out *domain.ContinuousPlanningAuthorization, d domain.PlanningDocument, requirementIDs, paths, predecessorIDs []string) error {
	if err := validateTaskScope(tx, paths); err != nil {
		return err
	}
	out.RequirementIDs = slices.Clone(requirementIDs)
	out.AllowedPaths = slices.Clone(paths)
	out.PredecessorTaskIDs = slices.Clone(predecessorIDs)
	var err error
	out.RequirementRevisions, err = continuousRequirementRevisions(tx, d, requirementIDs)
	if err != nil {
		return err
	}
	out.PredecessorAuthorizationVersions, err = continuousPredecessors(tx, *out, predecessorIDs)
	return err
}

func continuousRequirementRevisions(tx *store.Tx, d domain.PlanningDocument, ids []string) (map[string]int64, error) {
	bindings, err := requirementBindings(tx, ids)
	if err != nil {
		var problem *domain.Error
		if !errors.Is(err, domain.ErrNotFound) && !errors.As(err, &problem) {
			return nil, err
		}
		return nil, domain.Fail("planning_requirements_changed", "指定需求不存在或已撤销")
	}
	for id, rev := range bindings {
		if !goalAllowsRequirement(tx, d, id) {
			return nil, domain.Fail("planning_requirements_changed", "指定需求尚未纳入已批准目标")
		}
		var pending domain.RequirementChange
		err := tx.Get("requirement_change", requirementRevisionID(id, rev), &pending)
		if err == nil && pending.State != "applied" && pending.State != "superseded" {
			return nil, domain.Fail("planning_requirements_changed", "需求变更尚未完成规划")
		}
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return nil, err
		}
	}
	return bindings, nil
}

func continuousPredecessors(tx *store.Tx, g domain.ContinuousPlanningAuthorization, ids []string) (map[string]int64, error) {
	values := map[string]int64{}
	for _, id := range ids {
		var t domain.Task
		if err := tx.Get("task", id, &t); err != nil {
			if !errors.Is(err, domain.ErrNotFound) {
				return nil, err
			}
			return nil, domain.Fail("planning_predecessor_changed", "指定前序任务不存在")
		}
		if t.State == "cancelled" || t.ApprovedVersion == 0 || t.AuthorizationVersion == 0 ||
			t.GoalVersion != g.GoalVersion || t.GoalAuthorizationVersion != g.GoalAuthorizationVersion ||
			t.BaselineVersion != g.BaselineVersion || t.BaselineDigest != g.BaselineDigest {
			return nil, domain.Fail("planning_predecessor_changed", "前序任务不属于当前已批准的目标和基线")
		}
		if err := requirementTaskGate(tx, t); err != nil {
			var problem *domain.Error
			if !errors.As(err, &problem) {
				return nil, err
			}
			return nil, domain.Fail("planning_predecessor_changed", "前序任务需求授权已变化")
		}
		values[id] = t.AuthorizationVersion
	}
	return values, nil
}

// Every scheduler reservation/application must recheck the current version and
// actual authorities. A revision/withdrawal never changes existing Run grants.
func continuousPlanningAuthorizationCurrent(tx *store.Tx, g domain.ContinuousPlanningAuthorization) error {
	var stored domain.ContinuousPlanningAuthorization
	err := tx.Get(continuousPlanningAuthorizationKind, g.WorkShareID, &stored)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Fail("planning_authorization_missing", "Owner 尚未授权持续规划")
	}
	if err != nil {
		return err
	}
	if !stored.Enabled {
		return domain.Fail("planning_authorization_revoked", "Owner 已撤销持续规划授权")
	}
	if stored.Version != g.Version {
		return domain.Fail("planning_authorization_changed", "持续规划授权已经修订")
	}
	// Do not trust caller-supplied scope, predecessor or rule text even if its
	// version matches. Compare the exact durable object.
	want, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	got, err := json.Marshal(g)
	if err != nil {
		return err
	}
	if string(got) != string(want) {
		return domain.Fail("planning_authorization_changed", "授权对象与 Owner 已确认记录不一致")
	}
	f, d, err := continuousPlanningBinding(tx, g.WorkShareID)
	if err != nil {
		return err
	}
	switch {
	case f.ProjectID != g.ProjectID || f.PolicyVersion != g.PolicyVersion || f.TestPolicyVersion != g.TestPolicyVersion:
		return domain.Fail("planning_policy_changed", "项目或检查策略已变化")
	case f.GoalVersion != g.GoalVersion || f.GoalAuthorizationVersion != g.GoalAuthorizationVersion:
		return domain.Fail("planning_goal_changed", "已批准目标或目标授权版本已变化")
	case f.BaselineVersion != g.BaselineVersion || f.BaselineDigest != g.BaselineDigest:
		return domain.Fail("planning_baseline_changed", "确认的共享基线已变化")
	case f.WorkShareVersion != g.WorkShareVersion || f.NodeID != g.NodeID:
		return domain.Fail("planning_share_changed", "工作份额或原主责节点已变化")
	}
	if err = continuousPlanningScope(tx, &f, d, g.RequirementIDs, g.AllowedPaths, g.PredecessorTaskIDs); err != nil {
		var problem *domain.ScopePathError
		if errors.As(err, &problem) {
			return domain.Fail("planning_scope_changed", problem.Error())
		}
		return err
	}
	switch {
	case !maps.Equal(f.RequirementRevisions, g.RequirementRevisions):
		return domain.Fail("planning_requirements_changed", "需求内容版本已变化")
	case !maps.Equal(f.PredecessorAuthorizationVersions, g.PredecessorAuthorizationVersions):
		return domain.Fail("planning_predecessor_changed", "前序任务授权已变化")
	}
	return nil
}

func validateContinuousInputs(in domain.ContinuousPlanningAuthorizationRequest) error {
	if in.Enabled == nil || in.ExpectedVersion < 0 || !boundedText(in.Reason, 4096, true) {
		return domain.Fail("invalid_input", "必须明确启用或撤销、确认版本并记录原因")
	}
	if !*in.Enabled {
		return nil
	}
	if !boundedText(in.Rules, 16384, true) || len(in.AllowedPaths) == 0 || len(in.RequirementIDs) == 0 ||
		len(in.AllowedPaths) > 64 || len(in.RequirementIDs) > 64 || len(in.PredecessorTaskIDs) > 64 {
		return domain.Fail("invalid_input", "需要明确已确认规则、有限需求和路径范围")
	}
	for _, list := range [][]string{in.AllowedPaths, in.RequirementIDs, in.PredecessorTaskIDs} {
		seen := map[string]bool{}
		for _, v := range list {
			if !boundedText(v, 1024, true) || seen[v] {
				return domain.Fail("invalid_input", "授权范围不得重复或包含无效项目")
			}
			seen[v] = true
		}
	}
	return nil
}

func checkContinuousObserved(f domain.ContinuousPlanningAuthorization, in domain.ContinuousPlanningAuthorizationRequest) error {
	if in.ExpectedWorkShareVersion != f.WorkShareVersion || in.ExpectedNodeID != f.NodeID ||
		in.ExpectedGoalVersion != f.GoalVersion || in.ExpectedGoalAuthorizationVersion != f.GoalAuthorizationVersion ||
		in.ExpectedBaselineVersion != f.BaselineVersion || in.ExpectedBaselineDigest != f.BaselineDigest ||
		in.ExpectedPolicyVersion != f.PolicyVersion || in.ExpectedTestPolicyVersion != f.TestPolicyVersion ||
		!maps.Equal(in.ExpectedRequirementRevisions, f.RequirementRevisions) ||
		!maps.Equal(in.ExpectedPredecessorAuthorizationVersions, f.PredecessorAuthorizationVersions) {
		return domain.Fail("version_conflict", "工作份额、主责节点、目标、基线、需求或前序授权已变化；重新核对后确认")
	}
	return nil
}

func checkExclusiveRequirementGrant(tx *store.Tx, g domain.ContinuousPlanningAuthorization) error {
	grants, err := continuousPlanningGrants(tx)
	if err != nil {
		return err
	}
	for _, other := range grants {
		if other.WorkShareID == g.WorkShareID || !other.Enabled {
			continue
		}
		// A temporarily stale/blocked grant may recover after project
		// policy or evidence is resolved. Only an explicit Owner
		// withdrawal or scope revision releases its reservation.
		for _, req := range g.RequirementIDs {
			if slices.Contains(other.RequirementIDs, req) {
				return domain.Fail("conflict", "该需求已经在另一工作份额尚未撤销的持续规划授权中")
			}
		}
		if continuousPathsOverlap(g.AllowedPaths, other.AllowedPaths) {
			return domain.Fail("conflict", "路径范围与另一工作份额尚未撤销的持续规划授权重叠")
		}
	}
	return nil
}

// Conservative denial only: two original shares must not concurrently plan
// potentially overlapping paths. Fold Windows path aliases even on a Center
// host running Linux; this does not change the literal execution scope.
func continuousPathsOverlap(left, right []string) bool {
	normalize := func(paths []string) []string {
		out := make([]string, 0, len(paths))
		for _, p := range paths {
			parts := strings.Split(strings.ToLower(p), "/")
			for i := range parts {
				parts[i] = strings.TrimRight(parts[i], ". ")
			}
			out = append(out, strings.Join(parts, "/"))
		}
		return out
	}
	return protectedOverlap(normalize(left), normalize(right))
}

// The Owner must explicitly confirm the version and observed context, both
// when first enabling a grant and when accepting/changing standing rule text.
func (s *Service) SetContinuousPlanningAuthorization(ctx context.Context, a Actor, key, shareID string, in domain.ContinuousPlanningAuthorizationRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if err := validateContinuousInputs(in); err != nil {
		return nil, err
	}
	return s.mutate(ctx, a, key, "continuous_planning."+shareID, in, func(tx *store.Tx) (any, error) {
		var old domain.ContinuousPlanningAuthorization
		err := tx.Get(continuousPlanningAuthorizationKind, shareID, &old)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return nil, err
		}
		if err = version(old.Version, in.ExpectedVersion); err != nil {
			return nil, err
		}
		var next domain.ContinuousPlanningAuthorization
		event := "continuous_planning.authorized"
		if *in.Enabled {
			next, err = continuousPlanningFacts(tx, shareID, in.RequirementIDs, in.AllowedPaths, in.PredecessorTaskIDs)
			if err != nil {
				return nil, err
			}
			if err = checkContinuousObserved(next, in); err != nil {
				return nil, err
			}
			if err = checkExclusiveRequirementGrant(tx, next); err != nil {
				return nil, err
			}
			next.Enabled, next.Rules = true, in.Rules
		} else {
			if old.Version == 0 || !old.Enabled {
				return nil, domain.Fail("conflict", "不存在尚未撤销的持续规划授权")
			}
			next, event = old, "continuous_planning.revoked"
			next.Enabled = false // retain exact scope and prior rules for audit
		}
		next.Version, next.Reason, next.OwnerID, next.UpdatedAt = old.Version+1, in.Reason, a.ID, s.Now()
		if err = tx.Put(continuousPlanningAuthorizationKind, shareID, next); err != nil {
			return nil, err
		}
		// Immutable revision history can be reconstructed without trusting
		// consultation transcripts or modifying the planning document.
		if err = tx.Put("continuous_planning_authorization_history", fmt.Sprintf("%s_v%012d", shareID, next.Version), next); err != nil {
			return nil, err
		}
		return next, s.audit(tx, a, event, shareID, fmt.Sprintf("version=%d node=%s", next.Version, next.NodeID))
	})
}
