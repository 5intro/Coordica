package app

import (
	"context"
	"errors"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

type integrationStageError struct {
	publication          *domain.PublicationObservation
	stage, code, message string
	cause                error
	blockingCandidateID  string
	dependencyTaskID     string
}

func (e *integrationStageError) Error() string {
	if e.message != "" {
		return e.message
	}
	return "集成当前阶段暂不可执行"
}
func (e *integrationStageError) Unwrap() error { return e.cause }

func exactIntegrationHold(c domain.Candidate) *domain.IntegrationHold {
	h := c.IntegrationHold
	if h != nil && h.CandidateID == c.ID && h.CandidateVersion == c.Version && h.Commit == c.Commit {
		return h
	}
	return nil
}

// The existing publication mutex provides one writer. A durable unresolved
// intent is a stronger fence than candidate-local holds. Independent read-only
// preparation and local validation may advance behind it. No new publication is started.
func (w *Integrator) tickDirect(ctx context.Context, candidates []domain.Candidate, intents []domain.Intent) error {
	s := w.Service
	var pending *domain.Intent
	for _, in := range intents {
		if in.State == "dispatching" || in.State == "unknown" {
			// Preserve the existing hosted/node merge waiting semantics even
			// if an older persisted intent is present after a config change.
			if in.PublicationMode == "github" {
				wait, e := w.nodeMergeWaiting(ctx, in)
				if e != nil {
					return e
				}
				if wait {
					continue
				}
				return w.reconcile(ctx, in)
			}
			i := in
			pending = &i
			break
		}
	}
	hadPending := pending != nil
	var firstErr error
	if pending != nil {
		var c domain.Candidate
		if e := s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("candidate", pending.CandidateID, &c) }); e != nil {
			return e
		}
		h := exactIntegrationHold(c)
		due := h == nil || h.Stage != "remote_write_unknown" || h.IntentID != pending.ID || !s.Now().Before(h.RetryAt)
		if !due && h.SharedRepository {
			var issue *domain.RepositoryNetworkIssue
			if e := s.DB.View(ctx, func(tx *store.Tx) error { var e error; issue, e = repositoryIssue(tx); return e }); e != nil {
				return e
			}
			due = issue == nil || !s.Now().Before(issue.RetryAt)
		}
		if due {
			e := w.reconcile(ctx, *pending)
			if e == nil {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := w.holdUnknownIntegration(ctx, *pending, e); err != nil {
				return err
			}
			firstErr = errors.New("远端写入结果尚未核对；仅处理独立准备与本地验证")
		}
	}
	for _, c := range candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Direct-mode projects can nonetheless have an explicitly migrated
		// fixed candidate whose PR belongs to the original member. Observe
		// only that exact PR, never the legacy Center publisher. An unknown
		// direct intent blocks even remote inspections in this tick.
		if !hadPending && (c.State == "reviewing" || c.State == "review_only") {
			if _, handled, err := w.syncMigratedCandidatePR(ctx, c, false); err != nil {
				return err
			} else if handled {
				continue
			}
		}
		eligible, e := w.eligible(ctx, c)
		if e != nil {
			return e
		}
		if !eligible {
			continue
		}
		h := exactIntegrationHold(c)
		if hadPending && c.State == "ready_to_land" {
			// This is a waiting candidate, not a new remote write grant.
			if h == nil || h.Code != "publication_barrier" || h.BlockingCandidateID != pending.CandidateID {
				wait := &integrationStageError{stage: "pre_intent_gate", code: "publication_barrier", message: "另一个远端写入意图结果未知；必须先核对原意图，不能发起新的写入。", blockingCandidateID: pending.CandidateID}
				if e := w.recordIntegrationHold(ctx, c, "pre_intent_gate", wait, ""); e != nil {
					return e
				}
			}
			continue
		}
		if c.State == "accepted" || c.State == "prechecking" || c.State == "validating" || c.State == "ready_to_land" {
			// Read the same explicit dependency facts used by task dispatch.
			// The artifact alone cannot establish an upstream acceptance.
			var dependency string
			if e := s.DB.View(ctx, func(tx *store.Tx) error {
				var task domain.Task
				if err := tx.Get("task", c.TaskID, &task); err != nil {
					return err
				}
				var err error
				dependency, err = integrationDependency(tx, task)
				return err
			}); e != nil {
				return e
			}
			if dependency != "" {
				if h == nil || h.Code != "publication_dependency" || h.DependencyTaskID != dependency {
					stage := "validate"
					if c.State == "accepted" {
						stage = "prepare"
					} else if c.State == "ready_to_land" {
						stage = "pre_intent_gate"
					}
					wait := &integrationStageError{stage: stage, code: "publication_dependency", message: "候选的显式前置任务尚未集成或验证；独立准备暂不可执行。", dependencyTaskID: dependency}
					if e := w.recordIntegrationHold(ctx, c, stage, wait, ""); e != nil {
						return e
					}
				}
				continue
			}
		}
		if h != nil && h.Code != "publication_barrier" && h.Code != "publication_dependency" && s.Now().Before(h.RetryAt) {
			if !h.SharedRepository {
				// A critical test may have been replaced by matching
				// positive evidence without bumping the candidate version.
				// Read only the gate here; no remote query while it blocks.
				if h.Code != "blocking_tests" {
					continue
				}
				var blocked bool
				if e := s.DB.View(ctx, func(tx *store.Tx) error {
					failures, e := blockingTestFailures(tx, c.Main, c.Commit)
					blocked = len(failures) > 0
					return e
				}); e != nil {
					return e
				}
				if blocked {
					continue
				}
			} else {
				// A manual shared repository check can recover sooner than the
				// recorded candidate retry. Otherwise respect the shared clock.
				var issue *domain.RepositoryNetworkIssue
				if e := s.DB.View(ctx, func(tx *store.Tx) error { var e error; issue, e = repositoryIssue(tx); return e }); e != nil {
					return e
				}
				if issue != nil && s.Now().Before(issue.RetryAt) {
					continue
				}
			}
		}
		stage := ""
		switch c.State {
		case "accepted":
			stage = "prepare"
			e = w.prepare(ctx, c)
		case "prechecking", "validating":
			stage = "validate"
			e = w.validate(ctx, c)
		case "ready_to_land":
			stage = "pre_intent_gate"
			e = w.land(ctx, c)
		default:
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// land may have committed a write intent even when the final call
		// returned an error. Re-read durable state before trying other work.
		var current domain.Candidate
		var unresolved *domain.Intent
		err := s.DB.View(ctx, func(tx *store.Tx) error {
			if err := tx.Get("candidate", c.ID, &current); err != nil {
				return err
			}
			all, err := store.List[domain.Intent](tx, "intent")
			if err != nil {
				return err
			}
			for _, i := range all {
				if i.CandidateID == c.ID && (i.State == "dispatching" || i.State == "unknown") {
					v := i
					unresolved = &v
					break
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if unresolved != nil {
			if e != nil {
				if err = w.holdUnknownIntegration(ctx, *unresolved, e); err != nil {
					return err
				}
			}
			// Stop immediately after an actual write grant. The next Tick
			// may reconcile it or advance independent local validation.
			if e != nil {
				return errors.New("远端写入结果尚未核对；等待原意图")
			}
			return nil
		}
		if current.Version != c.Version || current.State != c.State || current.Commit != c.Commit {
			if e != nil {
				return e
			}
			return w.clearStaleIntegrationHold(ctx, current.ID)
		}
		if e == nil {
			// An unchanged state can be an idempotent/no-op gate. Do not let
			// it monopolize an insertion-ordered queue.
			e = &integrationStageError{stage: stage, code: "waiting_gate", message: "当前阶段门禁尚未满足；保留原候选等待重新核对。"}
		}
		if err = w.recordIntegrationHold(ctx, c, stage, e, ""); err != nil {
			return err
		}
		var waiting *integrationStageError
		if firstErr == nil && !repositoryUnavailableError(e) && !(errors.As(e, &waiting) && waiting.code != "") {
			firstErr = errors.New("候选暂不可推进；已记录原因并保留原候选")
		}
	}
	return firstErr
}

func (w *Integrator) clearStaleIntegrationHold(ctx context.Context, id string) error {
	return w.Service.DB.Update(ctx, func(tx *store.Tx) error {
		var c domain.Candidate
		if e := tx.Get("candidate", id, &c); e != nil {
			return e
		}
		if c.IntegrationHold == nil || exactIntegrationHold(c) != nil {
			return nil
		}
		c.IntegrationHold = nil
		return tx.Put("candidate", id, c)
	})
}

func (w *Integrator) holdUnknownIntegration(ctx context.Context, in domain.Intent, cause error) error {
	var c domain.Candidate
	if e := w.Service.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("candidate", in.CandidateID, &c) }); e != nil {
		return e
	}
	return w.recordIntegrationHold(ctx, c, "remote_write_unknown", cause, in.ID)
}

func (w *Integrator) recordIntegrationHold(ctx context.Context, c domain.Candidate, stage string, cause error, intentID string) error {
	s := w.Service
	return s.DB.Update(ctx, func(tx *store.Tx) error {
		var current domain.Candidate
		if e := tx.Get("candidate", c.ID, &current); e != nil {
			return e
		}
		if current.ID != c.ID || current.Version != c.Version || current.State != c.State || current.Commit != c.Commit {
			return nil
		}
		var observation *domain.PublicationObservation
		if intentID != "" {
			var in domain.Intent
			if e := tx.Get("intent", intentID, &in); e != nil {
				return e
			}
			if in.CandidateID != c.ID || in.Desired != c.Commit || (in.State != "dispatching" && in.State != "unknown") {
				return nil
			}
			in.State = "unknown"
			if in.Publication == nil {
				in.Publication = &domain.PublicationObservation{ExpectedCommit: in.Expected, DesiredCommit: in.Desired}
			}
			observation = in.Publication
			if current.State == "landing" {
				current.State = "reconciling"
				current.Version++
			}
			in.Detail = "远端写入结果未确认；保留原意图，只读核对主线。"
			if e := tx.Put("intent", in.ID, in); e != nil {
				return e
			}
		}
		h := domain.IntegrationHold{CandidateID: c.ID, CandidateVersion: current.Version, Commit: c.Commit, Stage: stage, Code: "operational_failure", Message: "集成阶段读取或检查失败；保留固定候选，等待重新核对。", LastAttempt: s.Now(), Failures: 1, IntentID: intentID, Publication: observation}
		var st *integrationStageError
		if errors.As(cause, &st) {
			h.Stage = st.stage
			h.BlockingCandidateID = st.blockingCandidateID
			h.DependencyTaskID = st.dependencyTaskID
			if h.Publication == nil {
				h.Publication = st.publication
			}
			if st.code != "" {
				h.Code = st.code
				h.Message = st.message
			}
		}
		var de *domain.Error
		if errors.As(cause, &de) {
			switch de.Code {
			case "authorization_changed", "rules_changed", "version_conflict", "conflict", "baseline_changed", "initialization_required":
				h.Code = de.Code
				h.Message = "当前授权、版本、审查规则或检查门禁未满足；需重新核对固定候选。"
			case "forbidden":
				h.Code = de.Code
				h.Message = "当前操作权限或独立复核授权已不满足；不会发布固定候选。"
			case "review_unresolved":
				h.Code = de.Code
				h.Message = "固定候选仍有未解决或未核验的审查意见；不会发布。"
			case "budget":
				h.Code = de.Code
				h.Message = "当前阶段执行额度不足；不得自动增加授权。"

			}
		}
		if old := exactIntegrationHold(c); old != nil && old.Stage == h.Stage && old.IntentID == h.IntentID {
			h.Failures = min(old.Failures+1, 12)
		}
		h.RetryAt = h.LastAttempt.Add(min(5*time.Second*time.Duration(1<<min(h.Failures-1, 5)), 2*time.Minute))
		if repositoryUnavailableError(cause) {
			issue, e := repositoryIssue(tx)
			if e != nil {
				return e
			}
			if issue != nil {
				h.SharedRepository = true
				h.Code = issue.Code
				h.Message = issue.Message
				h.LastAttempt = issue.LastAttempt
				h.RetryAt = issue.RetryAt
				h.Failures = issue.Failures
			}
		}
		if intentID != "" {
			h.Stage = "remote_write_unknown"
			h.Message = "已存在远端写入意图但结果未确认；仅核对原意图与主线，不直接重发。 " + h.Message
		} else if h.Stage == "pre_intent_query" {
			h.Message = "主线读取失败；尚未发起推送。 " + h.Message
		} else if h.Stage == "pre_intent_gate" {
			h.Message = "尚未发起推送。 " + h.Message
		}
		current.IntegrationHold = &h
		return tx.Put("candidate", current.ID, current)
	})
}

// Publish returned positive proof that it never launched git push, or that a
// launched push received explicit rejection for the exact ref. Resolve
// only this exact durable intent. All ambiguous responses remain fenced.
func (w *Integrator) directPublishNotSent(ctx context.Context, in domain.Intent, cause error, rejected bool) error {
	s := w.Service
	if ctx.Err() != nil {
		return ctx.Err()
	} // restart will conservatively reconcile
	var next domain.Candidate
	if e := s.DB.Update(ctx, func(tx *store.Tx) error {
		var current domain.Intent
		if e := tx.Get("intent", in.ID, &current); e != nil {
			return e
		}
		if current.State != "dispatching" || current.CandidateID != in.CandidateID || current.Desired != in.Desired {
			return domain.Fail("conflict", "发布意图已变化")
		}
		if e := tx.Get("candidate", in.CandidateID, &next); e != nil {
			return e
		}
		if next.State != "landing" || next.Commit != in.Desired {
			return domain.Fail("conflict", "发布候选已变化")
		}
		current.State = "not_applied"
		current.Detail = "Git 推送尚未启动；保留原候选重新核对。"
		if rejected {
			current.Detail = "Git 已明确拒绝当前目标引用的推送；保留原候选重新核对。"
		}
		next.State = "ready_to_land"
		next.Detail = current.Detail
		next.Version++
		next.IntegrationHold = nil
		if e := tx.Put("intent", in.ID, current); e != nil {
			return e
		}
		if e := tx.Put("candidate", next.ID, next); e != nil {
			return e
		}
		return s.audit(tx, Actor{ID: "center"}, "integration.not_sent", next.ID, in.ID)
	}); e != nil {
		return e
	}
	stage := "pre_intent_gate"
	if rejected {
		stage = "remote_write_rejected"
		code := "lease_rejected"
		message := "Git 明确拒绝当前租约；本次写入未应用。重新读取主线与候选门禁后才允许继续。"
		if errors.Is(cause, gitops.ErrRemoteRejected) {
			code = "remote_rejected"
			message = "Git 远端明确拒绝目标引用；本次写入未应用。核对最新主线、仓库规则与候选门禁后才允许继续。"
		}
		cause = &integrationStageError{stage: stage, code: code, message: message, publication: in.Publication}
	} else if _, _, ok := safeRepositoryFailure(cause); ok {
		stage = "pre_intent_query"
		w.mu.Lock()
		var issue *domain.RepositoryNetworkIssue
		err := s.DB.View(ctx, func(tx *store.Tx) error { var e error; issue, e = repositoryIssue(tx); return e })
		if err == nil {
			cause = w.storeRepositoryFailure(ctx, stage, issue, cause)
		} else {
			cause = err
		}
		w.mu.Unlock()
	}
	if !rejected {
		cause = &integrationStageError{stage: stage, code: "push_not_launched", message: "本次 Git 推送尚未启动；重新核对最新主线和门禁。", cause: cause, publication: in.Publication}
	}
	return w.recordIntegrationHold(ctx, next, stage, cause, "")
}

// Persist direct publication facts independently of candidate phase. A crash
// before recording the push result leaves PushAttempts nil, never zero.
func (w *Integrator) recordPublicationObservation(ctx context.Context, in *domain.Intent, update func(*domain.PublicationObservation)) error {
	return w.Service.DB.Update(ctx, func(tx *store.Tx) error {
		var current domain.Intent
		if err := tx.Get("intent", in.ID, &current); err != nil {
			return err
		}
		if current.CandidateID != in.CandidateID || current.Expected != in.Expected || current.Desired != in.Desired || (current.State != "dispatching" && current.State != "unknown") {
			return domain.Fail("conflict", "发布意图已变化")
		}
		if current.Publication == nil {
			current.Publication = &domain.PublicationObservation{ExpectedCommit: current.Expected, DesiredCommit: current.Desired}
		}
		update(current.Publication)
		*in = current
		return tx.Put("intent", current.ID, current)
	})
}

func integrationDependency(tx *store.Tx, task domain.Task) (string, error) {
	for _, id := range task.Dependencies {
		var dep domain.Task
		if err := tx.Get("task", id, &dep); err != nil {
			return "", err
		}
		if dep.State != "integrated" && dep.State != "verified" {
			return id, nil
		}
	}
	return "", nil
}
