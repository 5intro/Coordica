package app

import (
	"context"
	"errors"
	"slices"
	"sort"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func (s *Service) ContinuousPlanningAuthorizations(ctx context.Context, a Actor) ([]domain.ContinuousPlanningAuthorizationStatus, error) {
	out := []domain.ContinuousPlanningAuthorizationStatus{}
	if err := owner(a); err != nil {
		return out, err
	}
	err := s.DB.View(ctx, func(tx *store.Tx) error {
		shares, err := store.List[domain.WorkShare](tx, "work_share")
		if err != nil {
			return err
		}
		grants, err := continuousPlanningGrants(tx)
		if err != nil {
			return err
		}
		eligibleRequirements, eligiblePredecessors, err := continuousPlanningEligible(tx)
		if err != nil {
			return err
		}
		byID := map[string]domain.ContinuousPlanningAuthorization{}
		for _, grant := range grants {
			byID[grant.WorkShareID] = grant
		}
		for _, sh := range shares {
			g := byID[sh.ID]
			if g.Version == 0 {
				g.WorkShareID, g.NodeID, g.WorkShareVersion = sh.ID, sh.NodeID, sh.Version
			}
			delete(byID, sh.ID)
			status, err := s.continuousPlanningOwnerStatus(tx, g)
			if err != nil {
				return err
			}
			status.EligibleRequirementIDs = availableContinuousRequirements(eligibleRequirements, grants, g.WorkShareID)
			status.EligiblePredecessorTaskIDs = slices.Clone(eligiblePredecessors)
			out = append(out, status)
		}
		for _, g := range byID {
			status, err := s.continuousPlanningOwnerStatus(tx, g)
			if err != nil {
				return err
			}
			status.EligibleRequirementIDs = availableContinuousRequirements(eligibleRequirements, grants, g.WorkShareID)
			status.EligiblePredecessorTaskIDs = slices.Clone(eligiblePredecessors)
			out = append(out, status)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Authorization.WorkShareID < out[j].Authorization.WorkShareID })
		return nil
	})
	return out, err
}

// Project the actual selectable objects from authoritative goal admission,
// never from stale conversation or a browser-supplied goal requirement list.
func continuousPlanningEligible(tx *store.Tx) ([]string, []string, error) {
	requirements, predecessors := []string{}, []string{}
	d, err := approvedContinuousGoal(tx)
	if err != nil {
		var problem *domain.Error
		if errors.As(err, &problem) {
			return requirements, predecessors, nil
		}
		return nil, nil, err
	}
	if err = baselineGate(tx, nil, false); err != nil {
		var problem *domain.Error
		if errors.As(err, &problem) {
			return requirements, predecessors, nil
		}
		return nil, nil, err
	}
	b, err := initialization(tx)
	if err != nil {
		return nil, nil, err
	}
	eligible, err := authorizedGoalRequirements(tx, d)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range eligible {
		if _, err := continuousRequirementRevisions(tx, d, []string{r.ID}); err != nil {
			var problem *domain.Error
			if errors.As(err, &problem) {
				continue
			}
			return nil, nil, err
		}
		requirements = append(requirements, r.ID)
	}
	tasks, err := store.List[domain.Task](tx, "task")
	if err != nil {
		return nil, nil, err
	}
	g := domain.ContinuousPlanningAuthorization{GoalVersion: d.Version, GoalAuthorizationVersion: d.AuthorizationVersion, BaselineVersion: b.ApprovedVersion, BaselineDigest: b.ApprovedDigest}
	for _, task := range tasks {
		// A cancelled predecessor cannot ever satisfy this authorization's
		// future accepted-stage obligation.
		if task.State == "cancelled" {
			continue
		}
		if _, err := continuousPredecessors(tx, g, []string{task.ID}); err != nil {
			var problem *domain.Error
			if errors.As(err, &problem) {
				continue
			}
			return nil, nil, err
		}
		predecessors = append(predecessors, task.ID)
	}
	sort.Strings(requirements)
	sort.Strings(predecessors)
	return requirements, predecessors, nil
}

func availableContinuousRequirements(ids []string, grants []domain.ContinuousPlanningAuthorization, shareID string) []string {
	out := []string{}
	occupied := map[string]bool{}
	for _, g := range grants {
		if g.Enabled && g.WorkShareID != shareID {
			for _, id := range g.RequirementIDs {
				occupied[id] = true
			}
		}
	}
	for _, id := range ids {
		if !occupied[id] {
			out = append(out, id)
		}
	}
	return out
}

func (s *Service) continuousPlanningOwnerStatus(tx *store.Tx, g domain.ContinuousPlanningAuthorization) (domain.ContinuousPlanningAuthorizationStatus, error) {
	authority, err := authorizationStatus(tx, g)
	if err != nil {
		return authority, err
	}
	authority.AuthorizationCurrent = authority.Status == "authorized"
	state, err := continuousPlanningStatus(tx, s, g)
	if err != nil {
		return authority, err
	}
	authority.Status, authority.Reason, authority.NextStep = state.Status, state.Reason, state.NextStep
	authority.RunID, authority.RemainingRequirementIDs = state.RunID, state.RemainingRequirementIDs
	return authority, nil
}

// This reports only current Owner authority; the trigger's readiness status
// projection must further account for pause, offline, pending work and coverage.
func authorizationStatus(tx *store.Tx, g domain.ContinuousPlanningAuthorization) (domain.ContinuousPlanningAuthorizationStatus, error) {
	out := domain.ContinuousPlanningAuthorizationStatus{Authorization: g, Status: "authorized", Reason: "已确认持续规划的有限范围", NextStep: "等待满足下一阶段触发条件；不等同于批准执行"}
	if err := continuousPlanningAuthorizationCurrent(tx, g); err != nil {
		var problem *domain.Error
		if errors.As(err, &problem) {
			out.Status, out.Reason, out.NextStep = problem.Code, problem.Message, "请核对当前授权并由 Owner 明确确认"
			return out, nil
		}
		if errors.Is(err, domain.ErrNotFound) {
			out.Status, out.Reason, out.NextStep = "planning_share_changed", "原工作份额已不存在", "保留历史记录，核对工作份额"
			return out, nil
		}
		return out, err
	}
	return out, nil
}

// History contains every explicit Owner revision, including revocations;
// neither history nor a stale record grants authority to a later planning run.
func (s *Service) ContinuousPlanningAuthorizationHistory(ctx context.Context, a Actor, shareID string) ([]domain.ContinuousPlanningAuthorization, error) {
	out := []domain.ContinuousPlanningAuthorization{}
	if err := owner(a); err != nil {
		return out, err
	}
	err := s.DB.View(ctx, func(tx *store.Tx) error {
		items, err := store.List[domain.ContinuousPlanningAuthorization](tx, "continuous_planning_authorization_history")
		if err != nil {
			return err
		}
		for _, g := range items {
			if g.WorkShareID == shareID {
				out = append(out, g)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Version > out[j].Version })
		return nil
	})
	return out, err
}
