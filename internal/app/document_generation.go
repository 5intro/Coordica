package app

import (
	"context"
	"encoding/json"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// Generate schedules one explicitly requested, metered Leader operation. Only
// the Center can supply the binding. No body, model or chat role is accepted.
func (d DocumentReviews) Generate(ctx context.Context, a Actor, key string, in domain.DocumentGenerationRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if in.Source.Kind != "requirement" || in.Source.ID == "" || in.Source.Revision < 1 {
		return nil, domain.Fail("invalid_input", "请选择一条当前需求")
	}
	var run domain.PlanningRun
	// Check project and source even before returning an idempotent receipt.
	return d.Service.mutateWithCheck(ctx, a, key, "document.generate", in, func(tx *store.Tx) error {
		source, err := selectInitializationRequirement(tx, a, &in.Source)
		if err != nil {
			return err
		}
		project, err := getProject(tx)
		if err != nil {
			return err
		}
		if project.ID != in.ProjectID {
			return errDocumentChanged
		}
		settings, err := automation(tx)
		if err != nil {
			return err
		}
		run = domain.PlanningRun{
			ID: ID("plan_"), Version: 1, Generation: 1, State: "queued", Purpose: domain.DocumentProposalPurpose,
			Leader: leaderChoice(settings), AutomationVersion: in.AutomationVersion,
			DocumentVersion: in.GoalVersion, AuthorizationVersion: in.AuthorizationVersion,
			BaselineVersion: in.BaselineVersion, BaselineDigest: in.BaselineDigest,
			RequirementRevisions: map[string]int64{source.ID: source.ContentRevision},
			DocumentBinding:      &domain.DocumentBinding{Source: *source, BaseDocumentVersion: in.BaseDocumentVersion},
		}
		return documentAuthority(tx, run)
	}, func(tx *store.Tx) (any, error) {
		runs, err := store.List[domain.PlanningRun](tx, "planning_run")
		if err != nil {
			return nil, err
		}
		for _, r := range runs {
			switch r.State {
			case "queued", "running", "cancel_requested", "pending_result", "unknown_live":
				return nil, domain.Fail("conflict", "请先等待当前 Leader 运行结束")
			}
		}
		history, err := documentHistory(tx, in.ProjectID)
		if err != nil {
			return nil, err
		}
		for _, p := range history.Proposals {
			if p.Current && p.Source.ID == in.Source.ID {
				return nil, domain.Fail("conflict", "请先审阅该需求已有的待审提案")
			}
		}
		goal, err := goalDocument(tx)
		if err != nil {
			return nil, err
		}
		settings, err := automation(tx)
		if err != nil {
			return nil, err
		}
		if planningGrant(settings, goal) <= 0 {
			return nil, domain.Fail("conflict", "Leader 可用规划额度不足")
		}
		if err = tx.Put("planning_run", run.ID, run); err != nil {
			return nil, err
		}
		return run, d.Service.audit(tx, a, "document.requested", run.ID, run.DocumentBinding.Source.ContentDigest)
	})
}

// The dedicated purpose must never fall through to a normal evaluation, even
// if its source was removed. Its grant cannot be transferred to a new attempt.
func documentRun(r domain.PlanningRun) bool {
	return r.Purpose == domain.DocumentProposalPurpose && r.DocumentBinding != nil && r.ID != "" && r.Leader != nil &&
		r.Attempt == 0 && r.MaxRetries == 0 && r.Generation == 1 && r.ScopeRequestID == "" && r.RequirementChangeID == "" &&
		r.FailureAssessmentID == "" && r.ConversationID == "" && r.AccountingTarget == "" && len(r.RequirementRevisions) == 1 &&
		r.RequirementRevisions[r.DocumentBinding.Source.ID] == r.DocumentBinding.Source.ContentRevision
}

func documentAuthority(tx *store.Tx, r domain.PlanningRun) error {
	if !documentRun(r) || !documentGoalAllows(tx, r, r.DocumentBinding.Source.ID) {
		return errDocumentChanged
	}
	p, err := getProject(tx)
	if err != nil {
		return err
	}
	if p.Paused {
		return domain.Fail("paused", "项目已暂停，无法生成文档提案")
	}
	v, err := documentVersion(tx, p.ID)
	if err != nil {
		return err
	}
	settings, err := automation(tx)
	if err != nil {
		return err
	}
	if settings.Version != r.AutomationVersion || leaderSelection(settings) != *r.Leader || v != r.DocumentBinding.BaseDocumentVersion {
		return errDocumentChanged
	}
	if err = baselineGate(tx, nil, false); err != nil {
		return err
	}
	b, err := initialization(tx)
	if err != nil {
		return err
	}
	if b.ApprovedDigest != r.BaselineDigest || b.ApprovedVersion != r.BaselineVersion {
		return errDocumentChanged
	}
	goal, err := goalDocument(tx)
	if err != nil {
		return err
	}
	if pending, err := pendingGoalRequirementChange(tx, goal); err != nil {
		return err
	} else if pending {
		return domain.Fail("conflict", "请先处理当前目标中的需求变更")
	}
	if _, err = boundInitializationRequirement(tx, &r.DocumentBinding.Source); err != nil {
		return errDocumentChanged
	}
	return nil
}
