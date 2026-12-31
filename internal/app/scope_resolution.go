package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
	"encoding/json"
	"reflect"
)

// Legacy unresolved requests have no NodeID, but the original Run has the
// authenticated immutable identity. Never infer identity from a display name.
func scopeRunBindingMatches(tx *store.Tx, t domain.Task, v domain.ScopeAssessment, r domain.Run) bool {
	if r.TaskID != t.ID || r.Kind != "implement" || r.ID != v.RunID || (v.NodeID != "" && v.NodeID != r.NodeID) {
		return false
	}
	id, err := developmentNode(tx, t)
	return err == nil && (id == "" || id == r.NodeID)
}

// A budget-only edit changes the task version without changing its scope.
// Advance only the matching decision in that transaction. A stale Owner
// form must refresh both versions before accepting or denying the request.
func advanceScopeBudgetVersion(tx *store.Tx, t domain.Task) error {
	if t.HoldReason != "scope_requested" && t.HoldReason != "scope_denied" {
		return nil
	}
	requests, err := store.List[domain.ScopeAssessment](tx, "scope_request")
	if err != nil {
		return err
	}
	for _, v := range requests {
		if v.TaskID != t.ID || v.Generation != t.Generation || v.AuthorizationVersion != t.AuthorizationVersion ||
			v.TaskVersion != t.Version || (v.State != "awaiting_owner" && v.State != "denied") {
			continue
		}
		v.TaskVersion++
		v.Version++
		if err := tx.Put("scope_request", v.ID, v); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) ResolveScopeRequest(ctx context.Context, a Actor, key, id string, in domain.ScopeResolutionRequest) (json.RawMessage, error) {
	return s.resolveScopeRequest(ctx, a, key, id, in, s.scopeVerifier)
}
func (s *Service) resolveScopeRequest(ctx context.Context, a Actor, key, id string, in domain.ScopeResolutionRequest, verify ScopeTreeVerifier) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if !reasonValid(in.Reason) || (in.Action != "approve" && in.Action != "deny") {
		return nil, domain.Fail("invalid_input", "必须明确审批/拒绝理由")
	}
	proof, replay, err := s.scopePreviewProof(ctx, a, key, id, in, verify)
	if err != nil || replay != nil {
		return replay, err
	}
	return s.mutate(ctx, a, key, "scope."+id+".resolve", in, func(tx *store.Tx) (any, error) {
		var v domain.ScopeAssessment
		if e := tx.Get("scope_request", id, &v); e != nil {
			return nil, e
		}
		if e := version(v.Version, in.ExpectedVersion); e != nil {
			return nil, e
		}
		if v.State != "awaiting_owner" && v.State != "denied" && !(v.State == "blocked" && in.Action == "deny") {
			return nil, domain.Fail("conflict", "范围申请尚未形成可审批的建议")
		}
		var t domain.Task
		if e := tx.Get("task", v.TaskID, &t); e != nil {
			return nil, e
		}
		if e := version(t.Version, in.ExpectedTaskVersion); e != nil {
			return nil, e
		}
		var old domain.Run
		if e := tx.Get("run", v.RunID, &old); e != nil {
			return nil, e
		}
		if (v.TaskVersion != t.Version && !(v.State == "blocked" && in.Action == "deny")) || !scopeRunBindingMatches(tx, t, v, old) || v.Generation != t.Generation || old.Generation != v.Generation ||
			old.AuthorizationVersion != v.AuthorizationVersion || t.AuthorizationVersion != v.AuthorizationVersion || !old.Quiescent ||
			(old.State != "stopped" && old.State != "lost") || t.GoalVersion != v.GoalVersion || t.GoalAuthorizationVersion != v.GoalAuthorizationVersion ||
			(t.HoldReason != "scope_requested" && !(v.State == "denied" && t.HoldReason == "scope_denied")) || t.CurrentRunID != "" || t.CurrentCandidateID != "" || t.State != "executing" {
			return nil, domain.Fail("conflict", "原执行、开发节点、范围申请或任务授权已变化")
		}
		if e := requireQuiescence(tx, t.ID); e != nil {
			return nil, e
		}
		// Preserve original worker for imported outstanding legacy requests.
		if t.DevelopmentNodeID == "" && t.CodexPilotNodeID == "" {
			t.DevelopmentNodeID = old.NodeID
		}
		if in.Action == "approve" {
			p, e := getProject(tx)
			if e != nil {
				return nil, e
			}
			if old.CandidateID != "" {
				c, e := scopeRepairCandidate(tx, t, p, old)
				if e != nil || proof == nil || proof.Repair == nil || !reflect.DeepEqual(c, proof.Repair) {
					return nil, domain.Fail("conflict", "原修复候选已变化，不授予范围")
				}
			}
			if !scopeProofMatches(proof, v, t, old, p) {
				return nil, domain.Fail("conflict", "范围预览的原任务、提交或项目策略已变化")
			}
			if v.PreservationRequired || v.Preservation != nil {
				continuation, e := approvedContinuation(v, t, old, p, v.ProposedPaths, t.AuthorizationVersion+1)
				if e != nil {
					return nil, e
				}
				t.ScopeContinuation = continuation
			}
			if p.PolicyVersion != v.PolicyVersion || p.Paused {
				return nil, domain.Fail("conflict", "项目策略已变化")
			}
			if e = goalGate(tx, &t, false); e != nil {
				return nil, e
			}
			var d domain.PlanningDocument
			if e = tx.Get("planning_document", "current", &d); e != nil {
				return nil, e
			}
			if !containsPaths(v.ProposedPaths, t.AllowedPaths) || !containsPaths(v.ProposedPaths, v.Paths) ||
				!containsPaths(append(append([]string{}, t.AllowedPaths...), v.Paths...), v.ProposedPaths) {
				return nil, domain.Fail("scope", "建议必须保留原权限并仅增加真实申请权限")
			}
			if e = literalScope(v.ProposedPaths, d.AllowedRoots); e != nil {
				return nil, e
			}
			if e = validateTaskScope(tx, v.ProposedPaths); e != nil {
				return nil, e
			}
			if protectedOverlap(v.ProposedPaths, p.ProtectedPaths) {
				return nil, domain.Fail("protected_scope", "申请与保护路径重叠")
			}
			if taskTimeExhausted(tx, t) || goalTimeExhausted(tx, d) || t.Retries >= t.MaxRetries {
				return nil, domain.Fail("budget", "累计额度或重试次数不足")
			}
			t.AllowedPaths = append([]string{}, v.ProposedPaths...)
			t.AuthorizationVersion++
			t.State = "ready"
			t.HoldReason = ""
			t.ApprovedVersion = t.Version + 1
			v.State = "consumed"
		} else {
			t.HoldReason = "scope_denied"
			// Denial may continue only the proven original-scope edits. If
			// any difference cannot be restored here, keep the denied hold.
			if v.PreservationRequired || v.Preservation != nil {
				p, e := getProject(tx)
				if e != nil {
					return nil, e
				}
				t.ScopeContinuation, _ = approvedContinuation(v, t, old, p, t.AllowedPaths, t.AuthorizationVersion)
			}
			v.State = "denied"
		}
		v.Resolution = in.Reason
		v.Version++
		t.Version++
		v.TaskVersion = t.Version
		if e := tx.Put("task", t.ID, t); e != nil {
			return nil, e
		}
		if e := tx.Put("scope_request", v.ID, v); e != nil {
			return nil, e
		}
		return v, s.audit(tx, a, "scope."+in.Action, v.ID, in.Reason)
	})
}

func saveScopeStopPreservation(tx *store.Tx, r domain.Run) error {
	requests, err := store.List[domain.ScopeAssessment](tx, "scope_request")
	if err != nil {
		return err
	}
	for _, v := range requests {
		if v.RunID != r.ID || v.Generation != r.Generation || v.State != "waiting_stop" {
			continue
		}
		v.Preservation = r.ScopePreservation
		v.Version++
		if err = tx.Put("scope_request", v.ID, v); err != nil {
			return err
		}
	}
	return nil
}

func approvedContinuation(v domain.ScopeAssessment, t domain.Task, old domain.Run, p domain.Project, paths []string, authVersion int64) (*domain.ScopeContinuation, error) {
	if v.Preservation == nil || old.ScopePreservation == nil || !reflect.DeepEqual(v.Preservation, old.ScopePreservation) || domain.ValidateScopePreservation(v.Preservation, old) != nil || v.Preservation.State == "partial" {
		return nil, domain.Fail("conflict", "原执行尚无完整可校验的保全回执")
	}
	scope, e := gitops.NewScope(paths, p.ProtectedPaths)
	if e != nil {
		return nil, e
	}
	for _, change := range v.Preservation.Changes {
		if !scope.Check([]string{change.Path}).Allowed || gitops.ScopeSensitivePath(change.Path) {
			return nil, domain.Fail("scope", "保全差异超出批准范围")
		}
	}
	return &domain.ScopeContinuation{ScopeID: v.ID, OriginalRunID: old.ID, OriginalGeneration: old.Generation, Base: old.Base, ManifestSHA256: v.Preservation.ManifestSHA256, NodeID: old.NodeID, OriginalAuthorizationVersion: old.AuthorizationVersion, AuthorizationVersion: authVersion, Preservation: v.Preservation}, nil
}

func validateContinuationClaim(tx *store.Tx, t domain.Task, p domain.Project, n domain.Node, base string) error {
	c := t.ScopeContinuation
	if c == nil {
		return nil
	}
	if c.NodeID != n.ID || c.NodeID != t.DevelopmentNodeID || c.AuthorizationVersion != t.AuthorizationVersion || c.Base != base || c.Preservation == nil || c.ManifestSHA256 != c.Preservation.ManifestSHA256 {
		return domain.Fail("conflict", "原保全节点、固定提交或授权已变化，不能从零替代续作")
	}
	var v domain.ScopeAssessment
	if err := tx.Get("scope_request", c.ScopeID, &v); err != nil {
		return err
	}
	var old domain.Run
	if err := tx.Get("run", c.OriginalRunID, &old); err != nil {
		return err
	}
	if (v.State != "consumed" && v.State != "denied") || v.TaskID != t.ID || old.TaskID != t.ID || old.Generation != c.OriginalGeneration || old.NodeID != c.NodeID || old.Base != c.Base || old.AuthorizationVersion != c.OriginalAuthorizationVersion || !old.Quiescent || !reflect.DeepEqual(c.Preservation, old.ScopePreservation) || !reflect.DeepEqual(c.Preservation, v.Preservation) {
		return domain.Fail("conflict", "原 Run 与保全回执不再匹配")
	}
	_, err := approvedContinuation(v, t, old, p, t.AllowedPaths, c.AuthorizationVersion)
	return err
}

// A node that reconnects after an Owner stop confirmation may submit the
// original immutable preservation metadata separately. Never reopen the Run,
// update a newer generation or turn a late receipt into approval.
func (s *Service) RecordScopePreservation(ctx context.Context, a Actor, key, id string, in domain.ScopePreservationReceipt) (json.RawMessage, error) {
	return s.mutateWithCheck(ctx, a, key, "run."+id+".scope_preservation", in, func(tx *store.Tx) error {
		_, err := nodeConsoleActor(tx, a)
		return err
	}, func(tx *store.Tx) (any, error) {
		var r domain.Run
		if err := tx.Get("run", id, &r); err != nil {
			return nil, err
		}
		if r.NodeID != a.NodeID || r.Kind != "implement" || !r.Quiescent || !r.ScopePreservationRequired {
			return nil, domain.Fail("conflict", "需要原节点、已确认停止及范围保全请求")
		}
		if err := domain.ValidateScopePreservation(&in, r); err != nil {
			return nil, err
		}
		var t domain.Task
		if err := tx.Get("task", r.TaskID, &t); err != nil {
			return nil, err
		}
		if t.Generation != r.Generation || t.AuthorizationVersion != r.AuthorizationVersion || t.CurrentRunID != "" || t.HoldReason != "scope_requested" && t.HoldReason != "scope_denied" {
			return nil, domain.Fail("stale_run", "原范围申请或执行代次已变化")
		}
		requests, err := store.List[domain.ScopeAssessment](tx, "scope_request")
		if err != nil {
			return nil, err
		}
		found := false
		for _, v := range requests {
			if v.RunID != r.ID || v.Generation != r.Generation || (v.State != "waiting_stop" && v.State != "queued" && v.State != "awaiting_owner" && v.State != "denied" && v.State != "blocked") {
				continue
			}
			if !scopeRunBindingMatches(tx, t, v, r) {
				return nil, domain.Fail("conflict", "原节点不符")
			}
			found = true
			if r.ScopePreservation != nil && !reflect.DeepEqual(r.ScopePreservation, &in) && r.ScopePreservation.State != "partial" {
				return nil, domain.Fail("conflict", "已有完整保全回执，不允许替换")
			}
			v.Preservation = &in
			v.Version++
			if err = tx.Put("scope_request", v.ID, v); err != nil {
				return nil, err
			}
		}
		if !found {
			return nil, domain.Fail("conflict", "原范围申请已关闭")
		}
		r.ScopePreservation = &in
		r.Version++
		if err = tx.Put("run", id, r); err != nil {
			return nil, err
		}
		return r, s.audit(tx, a, "run.scope_preserved", id, in.ManifestSHA256)
	})
}

// A scope request may originate during a repair of an already rejected,
// fixed candidate C. Its original Run is the source of authority for C;
// only the exact immutable rejected candidate may be reused. It never
// inherits approval or the right to merge.
func scopeRepairCandidate(tx *store.Tx, t domain.Task, p domain.Project, old domain.Run) (*domain.Candidate, error) {
	var c domain.Candidate
	if err := tx.Get("candidate", old.CandidateID, &c); err != nil {
		return nil, err
	}
	if old.TaskID != t.ID || old.Kind != "implement" || old.CandidateID == "" || old.Base != c.Commit || c.TaskID != t.ID || c.State != "rejected" ||
		c.PolicyVersion != old.PolicyVersion || old.PolicyVersion != p.PolicyVersion || c.BaselineVersion != old.BaselineVersion || c.BaselineDigest != old.BaselineDigest {
		return nil, domain.Fail("conflict", "原修复输入候选已变化")
	}
	original := t
	original.AuthorizationVersion = c.AuthorizationVersion
	if e := rejectedRepairSource(tx, original, p, c); e != nil {
		return nil, e
	}
	return &c, nil
}
