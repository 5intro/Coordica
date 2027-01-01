package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func nodeTestsKind(projectID, nodeID string) string {
	return "node_tests_" + Hash(projectID+"\x00"+nodeID)
}
func nodeTestPermission(tx *store.Tx, projectID, nodeID string) (domain.NodeTestPermission, error) {
	// A valid paired node with a project starts with private-only access.
	// A persisted Owner decision, including disabled, always wins.
	p := domain.NodeTestPermission{NodeID: nodeID, Enabled: true}
	err := tx.Get("node_test_permission", nodeTestsKind(projectID, nodeID), &p)
	if errors.Is(err, domain.ErrNotFound) {
		err = nil
	}
	return p, err
}
func nodeOwnTestCapabilities(tx *store.Tx, nodeID string) (bool, bool, error) {
	var node domain.Node
	if err := tx.Get("node", nodeID, &node); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return false, false, nil
		}
		return false, false, err
	}
	if node.Revoked {
		return false, false, nil
	}
	p, err := getProject(tx)
	if errors.Is(err, domain.ErrNotFound) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	perm, err := nodeTestPermission(tx, p.ID, nodeID)
	return perm.Enabled, perm.Enabled, err
}
func ownerTestNode(tx *store.Tx, nodeID string) error {
	var n domain.Node
	if err := tx.Get("node", nodeID, &n); err != nil {
		return err
	}
	if n.Revoked {
		return domain.Fail("forbidden", "节点已撤销")
	}
	return nil
}
func (s *Service) NodeTests(ctx context.Context, a Actor, nodeID string) (domain.NodeTestsSnapshot, error) {
	out := domain.NodeTestsSnapshot{Tests: []domain.NodeTest{}, Checks: []domain.NodeTestCheckRef{}}
	err := s.DB.View(ctx, func(tx *store.Tx) error {
		if a.Role == "owner" {
			if err := ownerTestNode(tx, nodeID); err != nil {
				return err
			}
		} else {
			if _, err := nodeConsoleActor(tx, a); err != nil {
				return err
			}
			if nodeID != a.NodeID {
				return domain.Fail("forbidden", "只能查看本人测试")
			}
		}
		project, err := getProject(tx)
		if err != nil {
			return err
		}
		out.Permission, err = nodeTestPermission(tx, project.ID, nodeID)
		if err != nil {
			return err
		}
		if a.Role == "owner" || out.Permission.Enabled {
			out.Tests, err = store.List[domain.NodeTest](tx, nodeTestsKind(project.ID, nodeID))
			if err == nil {
				out.Checks, err = ownNodeTestChecks(tx, nodeID)
			}
			if err == nil {
				out.Executions, err = ownTestExecutions(tx, project.ID, nodeID)
			}
		}
		return err
	})
	return out, err
}
func (s *Service) SetNodeTestPermission(ctx context.Context, a Actor, key, nodeID string, in domain.NodeTestPermissionSave) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	return s.mutateWithCheck(ctx, a, key, "node.tests.permission."+nodeID, in, func(tx *store.Tx) error { return ownerTestNode(tx, nodeID) }, func(tx *store.Tx) (any, error) {
		p, err := getProject(tx)
		if err != nil {
			return nil, err
		}
		perm, err := nodeTestPermission(tx, p.ID, nodeID)
		if err != nil {
			return nil, err
		}
		if err = version(perm.Version, in.ExpectedVersion); err != nil {
			return nil, err
		}
		perm.Version++
		perm.Enabled = in.Enabled
		if err = tx.Put("node_test_permission", nodeTestsKind(p.ID, nodeID), perm); err != nil {
			return nil, err
		}
		return perm, s.audit(tx, a, "node.tests.permission", nodeID, fmt.Sprint(perm.Version))
	})
}
func (s *Service) SaveNodeTest(ctx context.Context, a Actor, key string, in domain.NodeTestSave) (json.RawMessage, error) {
	v := in.Test
	if !domain.ChatIdentifier.MatchString(v.ID) || !domain.ChatIdentifier.MatchString(v.TaskID) || !domain.ChatText(v.Name, 512, true) || !domain.ChatText(v.Description, 4096, false) ||
		!domain.ChatText(v.Procedure, 8192, true) || !domain.ChatText(v.ExpectedResult, 8192, true) || (v.RunID == "") != (v.CheckName == "") ||
		(v.RunID != "" && (!domain.ChatIdentifier.MatchString(v.RunID) || !domain.ChatText(v.CheckName, 128, true))) || (v.DeliveryID != "" && (v.RunID == "" || !domain.ChatIdentifier.MatchString(v.DeliveryID))) {
		return nil, domain.Fail("invalid_input", "测试定义、步骤、预期结果或关联检查无效")
	}
	var projectID string
	return s.mutateWithCheck(ctx, a, key, "node.tests.save", in, func(tx *store.Tx) error {
		if _, err := nodeConsoleActor(tx, a); err != nil {
			return err
		}
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		projectID = p.ID
		perm, err := nodeTestPermission(tx, p.ID, a.NodeID)
		if err != nil {
			return err
		}
		if !perm.Enabled {
			return domain.Fail("forbidden", "节点测试管理未获授权")
		}
		return version(perm.Version, in.PermissionVersion)
	}, func(tx *store.Tx) (any, error) {
		runs, err := store.List[domain.Run](tx, "run")
		if err != nil {
			return nil, err
		}
		// Assigned-but-never-claimed work is not sufficient. Historical claims
		// permit editing metadata only; they grant no execution/workspace access.
		if !slices.ContainsFunc(runs, func(r domain.Run) bool { return r.NodeID == a.NodeID && r.TaskID == v.TaskID && r.ID != "" }) {
			return nil, domain.Fail("forbidden", "只能关联本人实际领取过的任务")
		}
		kind := nodeTestsKind(projectID, a.NodeID)
		var old domain.NodeTest
		if err = tx.Get(kind, v.ID, &old); err != nil && !errors.Is(err, domain.ErrNotFound) {
			return nil, err
		}
		if err = version(old.Version, in.ExpectedVersion); err != nil {
			return nil, err
		}
		if old.Version == 0 {
			all, err := store.List[domain.NodeTest](tx, kind)
			if err != nil {
				return nil, err
			}
			if len(all) >= 128 {
				return nil, domain.Fail("invalid_input", "本机测试数量已达上限")
			}
		}
		if old.Version != 0 && old.RunID != "" && v.RunID == old.RunID && v.CheckName == old.CheckName && v.DeliveryID == old.DeliveryID &&
			(v.TaskID != old.TaskID || v.Name != old.Name || v.Procedure != old.Procedure || v.ExpectedResult != old.ExpectedResult || v.Description != old.Description) {
			return nil, domain.Fail("invalid_input", "定义已修改，请先清除旧检查关联")
		}
		test := domain.NodeTest{ID: v.ID, TaskID: v.TaskID, Name: v.Name, Description: v.Description, Procedure: v.Procedure, ExpectedResult: v.ExpectedResult, Enabled: v.Enabled, RunID: v.RunID, CheckName: v.CheckName, DeliveryID: v.DeliveryID, NodeID: a.NodeID, Version: old.Version + 1}
		if v.RunID != "" {
			test.Evidence, err = ownNodeTestEvidence(tx, a.NodeID, v)
			if err != nil {
				return nil, err
			}
		}
		if err = tx.Put(kind, v.ID, test); err != nil {
			return nil, err
		}
		return test, s.audit(tx, a, "node.tests.saved", v.ID, fmt.Sprint(test.Version))
	})
}
func ownNodeTestEvidence(tx *store.Tx, nodeID string, v domain.NodeTestDraft) (*domain.NodeTestEvidence, error) {
	denied := domain.Fail("forbidden", "未找到本人已停止的对应检查回执")
	var r domain.Run
	if err := tx.Get("run", v.RunID, &r); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, denied
		}
		return nil, err
	}
	if r.NodeID != nodeID || r.TaskID != v.TaskID || !r.Quiescent || r.FinishedAt == nil {
		return nil, denied
	}
	var checks []domain.CheckResult
	var commit, source string
	if v.DeliveryID != "" {
		var b nodeDeliveryBinding
		err := tx.Get("node_delivery", v.TaskID, &b)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return nil, err
		}
		if b.Grant.DeliveryID != v.DeliveryID {
			if err = tx.Get("node_delivery_history", v.DeliveryID, &b); err != nil {
				if errors.Is(err, domain.ErrNotFound) {
					return nil, denied
				}
				return nil, err
			}
		}
		g := b.Grant
		rec := b.LastReceipt
		if g.NodeID != nodeID || g.TaskID != v.TaskID || g.RunID != r.ID || g.DeliveryID != v.DeliveryID || rec == nil || rec.Evidence == nil || !rec.Evidence.Quiescent || rec.Evidence.Head != g.Spec.Head {
			return nil, denied
		}
		checks, commit, source = rec.Evidence.Checks, g.Spec.Head, "node_delivery"
	} else if r.TestReport != nil {
		checks, commit, source = r.TestReport.Checks, r.TestReport.Commit, "run"
	} else {
		checks, commit, source = r.CheckResults, r.Head, "run"
	}
	if _, err := gitops.ParseOID(commit); err != nil {
		return nil, denied
	}
	for _, ch := range checks {
		if ch.Name != v.CheckName {
			continue
		}
		state := "failed"
		if ch.Passed && ch.ExitCode == 0 {
			state = "passed"
		}
		return &domain.NodeTestEvidence{State: state, RunID: r.ID, CheckName: ch.Name, Commit: commit, Source: source}, nil
	}
	return nil, denied
}

// Offer only references to actual stopped receipts, not to a peer's candidate
// or the Center's independent verification of our implementation. No output,
// arguments, command text or workspace path is returned.
func ownNodeTestChecks(tx *store.Tx, nodeID string) ([]domain.NodeTestCheckRef, error) {
	out := []domain.NodeTestCheckRef{}
	runs, err := store.List[domain.Run](tx, "run")
	if err != nil {
		return nil, err
	}
	owned := map[string]domain.Run{}
	seen := map[string]bool{}
	for _, r := range runs {
		if r.NodeID == nodeID && r.Quiescent && r.FinishedAt != nil {
			owned[r.ID] = r
		}
	}
	add := func(r domain.Run, deliveryID string, checks []domain.CheckResult) error {
		for _, ch := range checks {
			if len(out) >= 256 {
				return nil
			}
			v := domain.NodeTestDraft{RunID: r.ID, TaskID: r.TaskID, CheckName: ch.Name, DeliveryID: deliveryID}
			key := r.ID + "\x00" + deliveryID + "\x00" + ch.Name
			if seen[key] {
				continue
			}
			ev, err := ownNodeTestEvidence(tx, nodeID, v)
			if err != nil {
				var f *domain.Error
				if errors.As(err, &f) && f.Code == "forbidden" {
					continue
				}
				return err
			}
			seen[key] = true
			out = append(out, domain.NodeTestCheckRef{TaskID: r.TaskID, DeliveryID: deliveryID, State: ev.State, RunID: ev.RunID, CheckName: ev.CheckName, Commit: ev.Commit, Source: ev.Source})
		}
		return nil
	}
	for i := len(runs) - 1; i >= 0 && len(out) < 256; i-- {
		r, ok := owned[runs[i].ID]
		if !ok {
			continue
		}
		checks := r.CheckResults
		if r.TestReport != nil {
			checks = r.TestReport.Checks
		}
		if err = add(r, "", checks); err != nil {
			return nil, err
		}
	}
	for _, kind := range []string{"node_delivery", "node_delivery_history"} {
		bindings, err := store.List[nodeDeliveryBinding](tx, kind)
		if err != nil {
			return nil, err
		}
		for i := len(bindings) - 1; i >= 0 && len(out) < 256; i-- {
			b := bindings[i]
			if b.Grant.NodeID != nodeID || b.LastReceipt == nil || b.LastReceipt.Evidence == nil {
				continue
			}
			r, ok := owned[b.Grant.RunID]
			if !ok {
				continue
			}
			if err = add(r, b.Grant.DeliveryID, b.LastReceipt.Evidence.Checks); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}
