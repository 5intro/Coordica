package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// A durable, bounded one-use record, keyed by task ID and the unchanged
// authorization version. Never an independently replayable execution grant.
type automaticDeliveryResumeRecord struct {
	AuthorizationVersion int64
	SourceRunID          string
	Granted              bool
	NextAttempt          time.Time
	BlockedVersion       int64
}

func automaticHeldDeliveryGate(tx *store.Tx, p domain.Project, t domain.Task, r domain.Run, now time.Time) error {
	deny := func() error {
		return domain.Fail("conflict", "原机自动接续条件未满足；保留原材料或等待 Owner 核对")
	}
	settings, err := automation(tx)
	if err != nil {
		return err
	}
	if !settings.Enabled || p.Paused || t.LeaderApproval != nil || t.ApprovedVersion == 0 || t.State != "ready" || t.DevelopmentNodeID == "" || t.DevelopmentNodeID != r.NodeID || t.Tool != "codex" || r.Tool != "codex" || r.Kind != "implement" || !r.Quiescent || r.FinishedAt == nil || (r.State != "failed" && r.State != "stopped") ||
		(t.HoldReason != "delivery_blocked" && t.HoldReason != "delivery_partial" && t.HoldReason != "delivery_verification") {
		return deny()
	}
	o := t.DeliveryOutcome
	if o == nil || o.Report == nil || o.ResumeAuthorized || o.ContinuationState != "waiting" || o.SourceRunID != r.ID || o.OriginalNodeID != r.NodeID {
		return deny()
	}
	// Existing Windows Runner transports terminal preflight failures as
	// environment_unready, with the finite specific adapter diagnosis in
	// its normalized delivery report. Keep that backwards-compatible pair;
	// ordinary tests/prose cannot independently classify an environment.
	failure := o.Report.DiagnosticCode
	if r.FailureKind != failure && r.FailureKind != "environment_unready" {
		return deny()
	}
	if failure == "environment_unready" && o.Report.ProcessState != "not_started" {
		return deny()
	}
	switch failure {
	case "environment_unready", "windows_execution_unready", "windows_sandbox_probe_failed", "windows_sandbox_read_failed", "windows_sandbox_write_failed", "windows_helper_canceled", "windows_helper_init_failed", "windows_command_not_started":
	default:
		return deny()
	}
	// Actual pre-launch proof, or a final accepted stopped artifact. A bare
	// stop acknowledgement after an unknown run cannot qualify.
	if o.Report.ProcessState == "not_started" {
		if o.ArtifactState != "not_accepted" || o.Head != r.Base {
			return deny()
		}
	} else if o.Report.ProcessState != "stopped" || o.ArtifactState != "accepted" || o.ArtifactID == "" {
		return deny()
	}
	var n domain.Node
	if e := tx.Get("node", r.NodeID, &n); e != nil {
		return e
	}
	if !requiresPreflight(n, r.Tool) || !executionPreflightReady(n, r.Tool, "implement") || n.LastSeen.Before(*r.FinishedAt) {
		return deny()
	}
	// Formal failures require affirmative later role-specific diagnostic
	// evidence as well as the independent current admission proof.
	switch failure {
	case "windows_helper_canceled", "windows_helper_init_failed", "windows_command_not_started":
		verified := false
		for _, v := range n.FormalExecution {
			if v.Role == "implement" && v.State == "verified" && v.Code == "ready" {
				verified = true
			}
		}
		if !verified || n.RuntimeIdentity == nil || !n.RuntimeIdentity.ObservedAt.After(*r.FinishedAt) {
			return deny()
		}
	}
	var mark automaticDeliveryResumeRecord
	if e := tx.Get("automatic_delivery_resume", t.ID, &mark); e == nil {
		if mark.AuthorizationVersion == t.AuthorizationVersion && (mark.Granted || mark.BlockedVersion == t.Version) {
			return deny()
		}
	} else if !errors.Is(e, domain.ErrNotFound) {
		return e
	}
	barrier, e := unknownConsultation(tx)
	if e != nil {
		return e
	}
	if barrier {
		return deny()
	}
	intents, e := store.List[domain.Intent](tx, "intent")
	if e != nil {
		return e
	}
	for _, in := range intents {
		if in.State == "dispatching" || in.State == "unknown" {
			return deny()
		}
	}
	return nil
}

func (w *Integrator) tickAutomaticDeliveryResume(ctx context.Context) error {
	var task domain.Task
	var mark automaticDeliveryResumeRecord
	now := w.Service.Now()
	err := w.Service.DB.Update(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if errors.Is(e, domain.ErrNotFound) {
			return nil
		}
		if e != nil {
			return e
		}
		settings, e := automation(tx)
		if e != nil {
			return e
		}
		if p.Paused || !settings.Enabled {
			return nil
		}
		tasks, e := store.List[domain.Task](tx, "task")
		if e != nil {
			return e
		}
		for _, t := range tasks {
			if t.DeliveryOutcome == nil || !t.DeliveryOutcome.Holding || t.DeliveryOutcome.ResumeAuthorized {
				continue
			}
			r, e := deliveryResumeGate(tx, p, t, now)
			if e != nil {
				if isContinuousDomainError(e) || errors.Is(e, domain.ErrNotFound) {
					continue
				}
				return e
			}
			if e = automaticHeldDeliveryGate(tx, p, t, r, now); e != nil {
				if isContinuousDomainError(e) || errors.Is(e, domain.ErrNotFound) {
					continue
				}
				return e
			}
			var old automaticDeliveryResumeRecord
			if e = tx.Get("automatic_delivery_resume", t.ID, &old); e == nil {
				if old.AuthorizationVersion == t.AuthorizationVersion && now.Before(old.NextAttempt) {
					continue
				}
			} else if !errors.Is(e, domain.ErrNotFound) {
				return e
			}
			task = t
			mark = automaticDeliveryResumeRecord{AuthorizationVersion: t.AuthorizationVersion, SourceRunID: r.ID, NextAttempt: now.Add(time.Minute)}
			return tx.Put("automatic_delivery_resume", t.ID, mark)
		}
		return nil
	})
	if err != nil || task.ID == "" {
		return err
	}
	in := domain.DeliveryResumeRequest{ExpectedVersion: task.Version, SourceRunID: task.DeliveryOutcome.SourceRunID, ExpectedHead: task.DeliveryOutcome.Head, Reason: "原节点恢复，中心按既有 Owner 批准自动接续一次"}
	_, err = w.prepareDeliveryResumeMode(ctx, Actor{ID: "center", Role: "system"}, fmt.Sprintf("auto-held-%s-%d", task.ID, task.AuthorizationVersion), task.ID, in, false, false, true)
	if err == nil {
		return nil
	}
	// Git outage is bounded by a durable cooldown; authority/material
	// conflicts retain the exact snapshot and wait for an Owner change.
	return w.Service.DB.Update(ctx, func(tx *store.Tx) error {
		var current domain.Task
		if e := tx.Get("task", task.ID, &current); e != nil {
			return e
		}
		var currentMark automaticDeliveryResumeRecord
		if e := tx.Get("automatic_delivery_resume", task.ID, &currentMark); e != nil {
			return e
		}
		if current.Version != task.Version || currentMark.Granted || currentMark.SourceRunID != mark.SourceRunID {
			return nil
		}
		var problem *domain.Error
		if ctx.Err() != nil {
			return nil
		}
		if errors.As(err, &problem) && problem.Code == "automatic_resume_busy" {
			return nil
		}
		network := repositoryUnavailableError(err) || problem != nil && problem.Code == "repository_unavailable"
		reason := "原固定材料或权限未能核对；保留原任务，需 Owner 核对后继续"
		if network {
			reason = "暂无法读取当前主干；保留原固定快照，等待仓库连接恢复"
		}
		if current.DeliveryOutcome != nil && current.DeliveryOutcome.Reason != reason {
			current.DeliveryOutcome.Reason = reason
			current.Version++
			if e := tx.Put("task", current.ID, current); e != nil {
				return e
			}
		}
		if network {
			return nil
		}
		currentMark.BlockedVersion = current.Version
		if e := tx.Put("automatic_delivery_resume", task.ID, currentMark); e != nil {
			return e
		}
		return w.Service.audit(tx, Actor{ID: "center"}, "task.automatic_delivery_resume_waiting", task.ID, "原固定材料或权限未能核对；保留原任务，需 Owner 核对后继续")
	})
}
