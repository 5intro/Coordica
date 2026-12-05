package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"coordica/internal/domain"
	"coordica/internal/store"
)

const dshBindingLinkKind = "dsh_binding_link"

// RequestDSHBindingLink records an explicit Owner decision. The Center's
// completion receipt establishes only Center quiescence; the local selector
// still needs Runner evidence tied to this original assignment.
func (s *Service) RequestDSHBindingLink(ctx context.Context, a Actor, key, taskID string, scope domain.DSHBindingLinkRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if !dshBindingSelector(scope.BindingID) || scope.RunID == "" || scope.NodeID == "" ||
		scope.TaskVersion < 1 || scope.RunVersion < 1 || scope.RunGeneration < 1 ||
		scope.BindingVersion < 1 || scope.BindingGeneration < 1 {
		return nil, domain.Fail("invalid_input", "需提供精确的任务、Run、节点与 DSH Binding 版本")
	}
	var old domain.DSHBindingLink
	check := func(tx *store.Tx) error {
		if err := checkDSHBindingLink(tx, taskID, scope); err != nil {
			return err
		}
		var err error
		old, err = getDSHBindingLink(tx, scope.RunID)
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// Recheck before replay. An original request cannot return its old
		// selector once the Owner has superseded that revision.
		if old.Revision != 1 || old.TaskID != taskID || old.Scope != scope || old.Status != domain.DSHBindingLinkPending {
			return domain.Fail("conflict", "此 Run 已记录另一个 DSH Binding 映射请求")
		}
		return nil
	}
	return s.mutateWithCheck(ctx, a, key, "task."+taskID+".dsh-binding-link", scope, check, func(tx *store.Tx) (any, error) {
		if old.Revision != 0 {
			return old, nil
		}
		link := domain.DSHBindingLink{TaskID: taskID, Scope: scope, Status: domain.DSHBindingLinkPending, Revision: 1}
		if err := tx.Put(dshBindingLinkKind, scope.RunID, link); err != nil {
			return nil, err
		}
		return link, s.audit(tx, a, "dsh.binding_link_requested", taskID, scope.RunID)
	})
}

func (s *Service) DSHBindingLink(ctx context.Context, a Actor, runID string) (domain.DSHBindingLink, error) {
	var link domain.DSHBindingLink
	err := s.DB.View(ctx, func(tx *store.Tx) error {
		if a.Role == "node" {
			node, err := nodeConsoleActor(tx, a)
			if err != nil {
				return err
			}
			var run domain.Run
			if err = tx.Get("run", runID, &run); err != nil {
				return err
			}
			if run.NodeID != node.ID {
				return domain.ErrNotFound
			}
		} else if err := owner(a); err != nil {
			return err
		}
		var err error
		if link, err = getDSHBindingLink(tx, runID); err != nil {
			return err
		}
		return checkDSHBindingLink(tx, link.TaskID, link.Scope)
	})
	if err != nil {
		return domain.DSHBindingLink{}, err
	}
	return link, nil
}

func getDSHBindingLink(tx *store.Tx, runID string) (domain.DSHBindingLink, error) {
	var link domain.DSHBindingLink
	err := tx.Get(dshBindingLinkKind, runID, &link)
	if err == nil && link.Revision == 0 {
		// Older pending records predate revisions and represent the first one.
		link.Revision = 1
	}
	return link, err
}

func checkDSHBindingLink(tx *store.Tx, taskID string, scope domain.DSHBindingLinkRequest) error {
	var task domain.Task
	if err := tx.Get("task", taskID, &task); err != nil {
		return err
	}
	var run domain.Run
	if err := tx.Get("run", scope.RunID, &run); err != nil {
		return err
	}
	if task.Version != scope.TaskVersion || run.Version != scope.RunVersion {
		return domain.Fail("version_conflict", "任务或 Run 版本已变化，请刷新后核对原分配")
	}
	// Settling a stopped Run clears CurrentRunID when handing control back to
	// the Owner. The task's retained generation still names its latest lease.
	if run.TaskID != task.ID || run.NodeID != scope.NodeID || run.Generation != scope.RunGeneration ||
		task.Generation != run.Generation || (task.CurrentRunID != "" && task.CurrentRunID != run.ID) {
		return domain.Fail("stale_run", "原 Run 或节点分配已变化")
	}
	if run.Kind != "implement" || run.Tool != "dsh" || run.State != "stopped" || !run.Quiescent || run.FinishedAt == nil {
		return domain.Fail("conflict", "需要已确认停止的 DSH 实现 Run")
	}
	if task.State != "executing" || task.HoldReason != "human_decision" || task.ApprovedVersion == 0 || task.CurrentCandidateID != "" {
		return domain.Fail("conflict", "仅可为等待人工处置的已批准任务请求映射")
	}
	var node domain.Node
	if err := tx.Get("node", run.NodeID, &node); err != nil {
		return err
	}
	if node.Revoked {
		return domain.Fail("forbidden", "原节点已撤销")
	}
	project, err := getProject(tx)
	if err != nil {
		return err
	}
	if project.Paused || run.AuthorizationVersion != task.AuthorizationVersion ||
		run.PolicyVersion != project.PolicyVersion || !grantedGoalAuthority(tx, &task, run) {
		return domain.Fail("authorization_changed", "原任务、目标或项目策略授权已变化")
	}
	return requireQuiescenceExceptDSHResume(tx, task.ID, scope.RunID)
}

func dshBindingSelector(id string) bool {
	return dshScopedSelector(id, "session_")
}

func dshScopedSelector(id, prefix string) bool {
	value, found := strings.CutPrefix(id, prefix)
	if !found || len(value) != 32 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
