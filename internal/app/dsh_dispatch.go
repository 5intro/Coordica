package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func supportsDSHDispatch(node domain.Node) bool {
	for _, cap := range node.Capabilities {
		if cap.Tool == "dsh" && cap.Available && cap.DSHWorkbenchResume && cap.DSHFollowupPreparation && cap.DSHFollowupExecution {
			return true
		}
	}
	return false
}

// Check the held resources, not the free pool: this reservation can own
// the last available second and its own exclusive locks.
func (s *Service) currentDispatchSlot(tx *store.Tx, r domain.DSHResumeAuthorization) (dshFollowupSlotRecord, error) {
	f, scope := r.Followup, r.Evidence.Scope
	var slot dshFollowupSlotRecord
	holdState := domain.DSHResourcesHeld
	if f.Dispatch.ID != "" && f.Dispatch.State != domain.DSHDispatchRequested {
		holdState = domain.DSHResourcesCommitted
	}
	if r.State != domain.DSHResumeAuthorized || r.Result != (domain.DSHResumeResult{}) || f.State != domain.DSHFollowupPrepared ||
		f.ResourceHold.State != holdState || f.ResourceHold.ID == "" || s.Now().UnixMilli() >= f.ResourceHold.UntilMS ||
		f.ResourceHold.UntilMS > f.ExpiresAtMS || f.ResourceHold.Seconds < 1 || f.ResourceHold.Seconds > domain.MaxDSHFollowupSeconds {
		return slot, domain.Fail("conflict", "需要仍有效的原输入和资源预留")
	}
	if err := tx.Get(dshFollowupSlot, scope.NodeID, &slot); err != nil {
		return slot, err
	}
	if slot.Hold != f.ResourceHold || slot.TaskID != r.TaskID || slot.RunID != scope.RunID || slot.NodeID != scope.NodeID || slot.ConfirmationID != f.ID {
		return slot, domain.Fail("conflict", "原资源预留归属已变化")
	}
	var node domain.Node
	if err := tx.Get("node", scope.NodeID, &node); err != nil {
		return slot, err
	}
	if !supportsDSHDispatch(node) {
		return slot, domain.Fail("conflict", "原 Runner 未启用第二问发送试点")
	}
	if err := checkDSHHeldNode(tx, slot); err != nil {
		return slot, err
	}
	if err := requireIdleDSHProcesses(tx, scope.NodeID); err != nil {
		return slot, err
	}
	return slot, checkDSHDispatchAllowance(tx, slot)
}

func checkDSHDispatchAllowance(tx *store.Tx, slot dshFollowupSlotRecord) error {
	var task domain.Task
	if err := tx.Get("task", slot.TaskID, &task); err != nil {
		return err
	}
	project, err := getProject(tx)
	if err != nil {
		return err
	}
	settings, err := automation(tx)
	if err != nil {
		return err
	}
	budgetOK := func(used, reserved, budget int64) bool {
		return reserved >= slot.Hold.Seconds && (!settings.EnforceTimeLimits || budget == 0 || used+reserved <= budget)
	}
	if task.GoalVersion != slot.GoalVersion || len(task.AllowedPaths) == 0 || project.ReservedSeconds < slot.Hold.Seconds ||
		!budgetOK(task.UsedSeconds, task.ReservedSeconds, task.BudgetSeconds) {
		return domain.Fail("budget", "原任务的预留或当前额度已变化")
	}
	if slot.GoalVersion != 0 {
		var goal domain.PlanningDocument
		if err := tx.Get("planning_document", "current", &goal); err != nil {
			return err
		}
		if !budgetOK(goal.UsedSeconds, goal.ReservedSeconds, goal.BudgetSeconds) {
			return domain.Fail("budget", "当前目标额度不足")
		}
	}
	if !slices.Equal(slot.HotResources, slices.Compact(slices.Sorted(slices.Values(task.HotResources)))) {
		return domain.Fail("conflict", "独占资源范围已变化")
	}
	for _, id := range slot.HotResources {
		var held string
		if err := tx.Get(dshFollowupHot, id, &held); err != nil {
			return err
		}
		var ordinary domain.Resource
		err := tx.Get("resource", id, &ordinary)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if held != slot.Hold.ID || err == nil && ordinary.TaskID != task.ID {
			return domain.Fail("conflict", "独占资源归属已变化")
		}
	}
	for _, id := range task.Dependencies {
		var dep domain.Task
		if err := tx.Get("task", id, &dep); err != nil {
			return err
		}
		if dep.State != "integrated" && dep.State != "verified" {
			return domain.Fail("conflict", "原任务依赖未就绪")
		}
	}
	return nil
}

// Authorizing a prompt supplies the exact bytes anew. Old preparations and
// reservations never supply a prompt body or opt in to native execution.
func (s *Service) AuthorizeDSHDispatch(ctx context.Context, a Actor, key, runID string, in domain.DSHDispatchDecision) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if len(in.Input) > 64<<10 || !utf8.ValidString(in.Input) || strings.TrimSpace(in.Input) == "" || Hash(in.Input) != in.InputSHA256 {
		return nil, domain.Fail("invalid_input", "请核对原第二问全文及其摘要")
	}
	var record domain.DSHResumeAuthorization
	check := func(tx *store.Tx) error {
		var err error
		record, err = scopedDSHResume(tx, a, runID)
		if err != nil {
			return err
		}
		f := record.Followup
		if f.Dispatch.ID != "" || in.ConfirmationID != f.ID || in.InputSHA256 != f.InputSHA256 || in.HoldID != f.ResourceHold.ID {
			return domain.Fail("conflict", "需要唯一的原输入确认及当前预留")
		}
		_, err = s.currentDispatchSlot(tx, record)
		return err
	}
	return s.mutateWithCheck(ctx, a, key, "dsh.dispatch_authorize."+runID, in, check, func(tx *store.Tx) (any, error) {
		d := domain.DSHFollowupDispatch{ID: ID("dsh_send_"), State: domain.DSHDispatchRequested, TargetGeneration: record.Evidence.Scope.BindingGeneration + 1}
		record.Followup.Dispatch = d
		if err := tx.Put(dshFollowupInputKind, d.ID, in.Input); err != nil {
			return nil, err
		}
		return s.saveDSHFollowup(tx, a, "dsh.dispatch_authorized", record)
	})
}

func (s *Service) checkDispatchStep(tx *store.Tx, a Actor, runID string, ref domain.DSHDispatchClaim, state string) (domain.DSHResumeAuthorization, error) {
	if a.Role != "node" {
		return domain.DSHResumeAuthorization{}, domain.Fail("forbidden", "需要原配对 Runner")
	}
	r, err := scopedDSHResume(tx, a, runID)
	if err != nil {
		return r, err
	}
	if r.Followup.Dispatch.State != state || r.DispatchClaim() != ref {
		return r, domain.Fail("conflict", "发送授权已被使用或归属已变化")
	}
	_, err = s.currentDispatchSlot(tx, r)
	return r, err
}

func (s *Service) TakeDSHDispatch(ctx context.Context, a Actor, key, runID string, ref domain.DSHDispatchClaim) (domain.DSHFollowupDelivery, error) {
	var r domain.DSHResumeAuthorization
	var body string
	check := func(tx *store.Tx) error {
		var err error
		r, err = s.checkDispatchStep(tx, a, runID, ref, domain.DSHDispatchRequested)
		return err
	}
	_, err := s.mutateWithCheck(ctx, a, key, "dsh.dispatch_take."+runID, ref, check, func(tx *store.Tx) (any, error) {
		if err := tx.Get(dshFollowupInputKind, ref.DispatchID, &body); err != nil {
			return nil, err
		}
		if Hash(body) != ref.InputSHA256 {
			return nil, domain.Fail("conflict", "发送正文与授权摘要不符")
		}
		if err := tx.Delete(dshFollowupInputKind, ref.DispatchID); err != nil {
			return nil, err
		}
		var slot dshFollowupSlotRecord
		if err := tx.Get(dshFollowupSlot, a.NodeID, &slot); err != nil {
			return nil, err
		}
		r.Followup.ResourceHold.State = domain.DSHResourcesCommitted
		slot.Hold = r.Followup.ResourceHold
		if err := tx.Put(dshFollowupSlot, a.NodeID, slot); err != nil {
			return nil, err
		}
		r.Followup.Dispatch.State = domain.DSHDispatchTaken
		r.Followup.Dispatch.TakenAtMS = s.Now().UnixMilli()
		if r.Followup.Dispatch.TakenAtMS >= slot.Hold.UntilMS {
			return nil, domain.Fail("conflict", "发送领取时限已届满")
		}
		return s.saveDSHFollowup(tx, a, "dsh.dispatch_taken", r)
	})
	if err != nil {
		return domain.DSHFollowupDelivery{}, err
	}
	return domain.DSHFollowupDelivery{Authorization: r, Input: body}, nil
}

// Each fence has a single winner. Neither a lost HTTP response nor a restart
// can issue another native operation with this dispatch.
func (s *Service) FenceDSHDispatch(ctx context.Context, a Actor, key, runID string, in domain.DSHDispatchCommand, prompt bool) (json.RawMessage, error) {
	if !dshScopedSelector(in.OpenCommandID, "command_") {
		return nil, domain.Fail("invalid_input", "需要下一代 Binding 的打开命令")
	}
	from, to := domain.DSHDispatchTaken, domain.DSHDispatchOpening
	if prompt {
		from, to = domain.DSHDispatchOpening, domain.DSHDispatchSending
	}
	var record domain.DSHResumeAuthorization
	check := func(tx *store.Tx) error {
		var err error
		record, err = s.checkDispatchStep(tx, a, runID, in.Claim, from)
		if err == nil && prompt && record.Followup.Dispatch.OpenCommandID != in.OpenCommandID {
			return domain.Fail("conflict", "下一代打开命令不符")
		}
		return err
	}
	return s.mutateWithCheck(ctx, a, key, "dsh.dispatch_"+to+"."+runID, in, check, func(tx *store.Tx) (any, error) {
		if s.Now().UnixMilli() >= record.Followup.ResourceHold.UntilMS {
			return nil, domain.Fail("conflict", "原生命令发送时限已届满")
		}
		record.Followup.Dispatch.State = to
		record.Followup.Dispatch.OpenCommandID = in.OpenCommandID
		return s.saveDSHFollowup(tx, a, "dsh.dispatch_"+to, record)
	})
}
