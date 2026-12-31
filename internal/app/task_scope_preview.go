package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
	"encoding/json"
)

// ScopeTreeVerifier checks the immutable original Git tree. Production uses
// the existing Integrator's repository, fixtures may inject a source verifier.
type ScopeTreeVerifier interface {
	VerifyScopeTree(context.Context, domain.Project, string, string, []string) (gitops.ScopePreview, error)
}

func (w *Integrator) VerifyScopeTree(ctx context.Context, p domain.Project, base, expectedMain string, paths []string) (gitops.ScopePreview, error) {
	if w.Git == nil {
		return gitops.ScopePreview{}, domain.Fail("scope", "固定仓库树尚不可用")
	}
	current, err := w.Base(ctx)
	if err != nil {
		return gitops.ScopePreview{}, err
	}
	if base == "" {
		base = current
	}
	if expectedMain == "" {
		expectedMain = base
	}
	if current != expectedMain {
		return gitops.ScopePreview{}, domain.Fail("conflict", "目标分支已变化，请先核对原固定提交")
	}
	oid, err := gitops.ParseOID(base)
	if err != nil {
		return gitops.ScopePreview{}, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.Git.PreviewScope(ctx, w.repo(), oid, paths, p.ProtectedPaths)
}

func (w *Integrator) PreviewTaskScope(ctx context.Context, a Actor, in domain.TaskScopePreviewRequest) (domain.TaskScopePreview, error) {
	result := domain.TaskScopePreview{Paths: []string{}, Warnings: []domain.ScopeImpactWarning{}, BlockedPaths: []string{}}
	if err := owner(a); err != nil {
		return result, err
	}
	if len(in.AllowedPaths) > 1000 {
		return result, domain.Fail("invalid_input", "预览范围过大")
	}
	var p domain.Project
	var task domain.Task
	var tasks []domain.Task
	var base, expectedMain string
	err := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		var err error
		if p, err = getProject(tx); err != nil {
			return err
		}
		if in.TaskID != "" {
			if err = tx.Get("task", in.TaskID, &task); err != nil {
				return err
			}
			if err = version(task.Version, in.ExpectedVersion); err != nil {
				return err
			}
			// Existing task preview binds to latest implementation Run's base.
			runs, e := store.List[domain.Run](tx, "run")
			if e != nil {
				return e
			}
			// Historical repair candidates may be intentionally invalidated
			// after a baseline revision. Select the current generation first;
			// only its original fixed input can constrain this preview.
			var latest *domain.Run
			for i := range runs {
				r := &runs[i]
				if r.TaskID == task.ID && r.Kind == "implement" && (latest == nil || r.Generation > latest.Generation) {
					latest = r
				}
			}
			if latest != nil {
				if latest.BaselineVersion != task.BaselineVersion || latest.BaselineDigest != task.BaselineDigest || latest.PolicyVersion != p.PolicyVersion {
					return domain.Fail("conflict", "最近实现执行所属基线或项目策略已变化")
				}
				base, expectedMain = latest.Base, latest.Base
				if latest.CandidateID != "" {
					candidate, e := scopeRepairCandidate(tx, task, p, *latest)
					if e != nil {
						return e
					}
					expectedMain = candidate.Main
				}
			}
		}
		roots, goal, protected, err := taskScopeInputs(tx)
		if err != nil {
			return err
		}
		if issue := taskScopeIssue(in.AllowedPaths, roots, goal, protected); issue != nil {
			result.Issues = append(result.Issues, *issue)
			result.BlockedPaths = append(result.BlockedPaths, issue.Path)
		}
		tasks, err = store.List[domain.Task](tx, "task")
		return err
	})
	if err != nil {
		return result, err
	}
	for _, p := range in.AllowedPaths {
		if !containsPaths(task.AllowedPaths, []string{p}) {
			result.AddedPaths = append(result.AddedPaths, p)
		}
	}
	for _, p := range task.AllowedPaths {
		if !containsPaths(in.AllowedPaths, []string{p}) {
			result.RemovedPaths = append(result.RemovedPaths, p)
		}
	}
	if len(result.Issues) > 0 {
		return result, nil
	}
	preview, err := w.VerifyScopeTree(ctx, p, base, expectedMain, in.AllowedPaths)
	if err != nil {
		// Never expose raw Git stderr, paths, credentials or a false completion.
		result.Warnings = append(result.Warnings, domain.ScopeImpactWarning{Kind: "tree_unavailable", Detail: "固定提交树不可用或目标分支已变化；无法确认范围影响"})
		return result, nil
	}
	result.Paths, result.BlockedPaths, result.Complete, result.BaseCommit = preview.Paths, preview.BlockedPaths, preview.Complete, preview.BaseCommit
	for _, warn := range preview.Warnings {
		result.Warnings = append(result.Warnings, domain.ScopeImpactWarning{Kind: warn.Kind, Path: warn.Path, Detail: warn.Detail})
	}
	scope, err := gitops.NewScope(in.AllowedPaths, p.ProtectedPaths)
	if err != nil {
		return result, err
	}
	for _, check := range p.Checks {
		m := domain.ScopeCheckMatch{Name: check.Name, Paths: []string{}, Detail: "静态路径交集，不运行检查"}
		for _, req := range check.RequiredPaths {
			if scope.Check([]string{req}).Allowed {
				m.Matched = true
				m.Paths = append(m.Paths, req)
			}
		}
		result.CheckMatches = append(result.CheckMatches, m)
	}
	for _, other := range tasks {
		if other.ID == in.TaskID || domain.TaskFinished(other) {
			continue
		}
		if otherScope, e := gitops.NewScope(other.AllowedPaths, nil); e == nil {
			for _, name := range result.Paths {
				if otherScope.Check([]string{name}).Allowed {
					if len(result.Conflicts) >= 300 {
						result.Complete = false
						break
					}
					result.Conflicts = append(result.Conflicts, domain.ScopeConflict{Path: name, TaskID: other.ID, Detail: scopeMergeOrder(task, other, tasks)})
				}
			}
		}
	}
	// An advisory response must be recognized stale if task or project changed
	// during the external Git read; never return complete against a newer task.
	err = w.Service.DB.View(ctx, func(tx *store.Tx) error {
		latest, e := getProject(tx)
		if e != nil {
			return e
		}
		if latest.PolicyVersion != p.PolicyVersion || latest.RepositoryURL != p.RepositoryURL || latest.TargetBranch != p.TargetBranch {
			return domain.Fail("conflict", "项目策略已变化")
		}
		if in.TaskID != "" {
			var current domain.Task
			if e = tx.Get("task", task.ID, &current); e != nil {
				return e
			}
			return version(current.Version, task.Version)
		}
		return nil
	})
	return result, err
}

// ResolveScopeRequest on the actual HTTP path verifies the real fixed tree
// before the versioned service transaction. The rechecked evidence cannot be
// accepted against different paths, task, base or repository policy.
func (w *Integrator) ResolveScopeRequest(ctx context.Context, a Actor, key, id string, in domain.ScopeResolutionRequest) (json.RawMessage, error) {
	return w.Service.resolveScopeRequest(ctx, a, key, id, in, w)
}

func (s *Service) scopePreviewProof(ctx context.Context, a Actor, key, id string, in domain.ScopeResolutionRequest, verify ScopeTreeVerifier) (*scopeApprovalProof, json.RawMessage, error) {
	if in.Action != "approve" {
		return nil, nil, nil
	}
	if raw, found, err := replayMutation(ctx, s, a, key, "scope."+id+".resolve", in, nil); err != nil || found {
		return nil, raw, err
	}
	if verify == nil {
		return nil, nil, domain.Fail("scope", "固定提交预览尚未配置，不授予新范围")
	}
	var proof scopeApprovalProof
	err := s.DB.View(ctx, func(tx *store.Tx) error {
		if e := tx.Get("scope_request", id, &proof.Scope); e != nil {
			return e
		}
		if e := tx.Get("task", proof.Scope.TaskID, &proof.Task); e != nil {
			return e
		}
		if e := tx.Get("run", proof.Scope.RunID, &proof.Run); e != nil {
			return e
		}
		var e error
		proof.Project, e = getProject(tx)
		if e != nil {
			return e
		}
		if proof.Run.CandidateID != "" {
			proof.Repair, e = scopeRepairCandidate(tx, proof.Task, proof.Project, proof.Run)
			if e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if (proof.Scope.State != "awaiting_owner" && proof.Scope.State != "denied") || proof.Scope.Version != in.ExpectedVersion || proof.Task.Version != in.ExpectedTaskVersion || len(proof.Scope.ProposedPaths) == 0 {
		return nil, nil, domain.Fail("conflict", "范围建议或任务版本已变化")
	}
	expectedMain := proof.Run.Base
	if proof.Repair != nil {
		expectedMain = proof.Repair.Main
	}
	proof.Preview, err = verify.VerifyScopeTree(ctx, proof.Project, proof.Run.Base, expectedMain, proof.Scope.ProposedPaths)
	if err != nil || !proof.Preview.Complete || len(proof.Preview.BlockedPaths) != 0 || proof.Preview.BaseCommit != proof.Run.Base {
		return nil, nil, domain.Fail("scope", "无法核对固定提交的完整范围，保留原授权")
	}
	return &proof, nil, nil
}

type scopeApprovalProof struct {
	Repair  *domain.Candidate
	Scope   domain.ScopeAssessment
	Task    domain.Task
	Run     domain.Run
	Project domain.Project
	Preview gitops.ScopePreview
}

func scopeProofMatches(p *scopeApprovalProof, v domain.ScopeAssessment, t domain.Task, r domain.Run, project domain.Project) bool {
	return p != nil && p.Scope.Version == v.Version && p.Task.Version == t.Version && p.Task.AuthorizationVersion == t.AuthorizationVersion && p.Task.BaselineVersion == t.BaselineVersion && p.Task.BaselineDigest == t.BaselineDigest && p.Run.ID == r.ID && p.Run.Version == r.Version && p.Run.Base == r.Base && p.Project.RepositoryURL == project.RepositoryURL && p.Project.TargetBranch == project.TargetBranch && p.Project.PolicyVersion == project.PolicyVersion
}

// Only explicit dependency facts determine advice. A naming or module
// heuristic must not become an invented merge order.
func scopeMergeOrder(task, other domain.Task, tasks []domain.Task) string {
	if task.ID == "" {
		return "与未结束任务权限重叠；尚无明确依赖，建议 Owner 先确认接口及合并顺序"
	}
	byID := map[string]domain.Task{}
	for _, t := range tasks {
		byID[t.ID] = t
	}
	depends := func(from, target string) bool {
		seen := map[string]bool{}
		var visit func(string) bool
		visit = func(id string) bool {
			if seen[id] {
				return false
			}
			seen[id] = true
			for _, dep := range byID[id].Dependencies {
				if dep == target || visit(dep) {
					return true
				}
			}
			return false
		}
		return visit(from)
	}
	if depends(task.ID, other.ID) && !depends(other.ID, task.ID) {
		return "当前任务依赖共享冲突任务，先验收并合并依赖任务，再刷新固定提交"
	}
	if depends(other.ID, task.ID) && !depends(task.ID, other.ID) {
		return "共享冲突任务依赖当前任务，先验收并合并当前任务，再由后续任务刷新固定提交"
	}
	return "共享范围重叠，但无可确认的单向依赖；请 Owner 协调接口/迁移及合并顺序，不自动排序"
}
