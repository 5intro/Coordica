package app

import (
	"context"
	"encoding/json"
	"reflect"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func reconfirmHandoffState(tx *store.Tx, id string, in domain.FixedHandoffReconfirmRequest) (domain.Task, domain.Candidate, domain.Project, fixedHandoffInput, error) {
	var t domain.Task
	var c domain.Candidate
	var p domain.Project
	var h fixedHandoffInput
	fail := func(e error) (domain.Task, domain.Candidate, domain.Project, fixedHandoffInput, error) {
		return t, c, p, h, e
	}
	if err := tx.Get("task", id, &t); err != nil {
		return fail(err)
	}
	if err := version(t.Version, in.ExpectedVersion); err != nil {
		return fail(err)
	}
	if t.State != "ready" || t.CurrentCandidateID != "" || t.CurrentRunID != "" || t.ReservedSeconds != 0 || t.Verification != nil || t.ScopeContinuation != nil ||
		(t.HoldReason != "paused" && t.HoldReason != "human_decision") {
		return fail(domain.Fail("conflict", "交接尚未处于暂停待核对状态"))
	}
	if err := requireQuiescence(tx, t.ID); err != nil {
		return fail(err)
	}
	if err := baselineGate(tx, nil, false); err != nil {
		return fail(err)
	}
	if err := goalGate(tx, &t, false); err != nil {
		return fail(err)
	}
	if err := tx.Get("task_fixed_handoff_input", id, &h); err != nil {
		return fail(err)
	}
	if h.Receipt.ID != in.HandoffID || h.Receipt.AuthorizationVersion != t.AuthorizationVersion || h.Receipt.MaterializedDigest == "" {
		return fail(domain.Fail("candidate_changed", "交接记录已变化"))
	}
	var err error
	p, err = getProject(tx)
	if err != nil {
		return fail(err)
	}
	source, err := handoffRepairCandidate(tx, t, p)
	if err != nil {
		return fail(err)
	}
	if source == nil {
		return fail(domain.Fail("candidate_changed", "固定候选授权已变化"))
	}
	c = *source
	runs, err := store.List[domain.Run](tx, "run")
	if err != nil {
		return fail(err)
	}
	for _, r := range runs {
		if r.TaskID == id && r.AuthorizationVersion == t.AuthorizationVersion {
			return fail(domain.Fail("conflict", "交接后已有执行记录，不可重置本次确认"))
		}
	}
	return t, c, p, h, nil
}

func (w *Integrator) PreviewFixedHandoffReconfirm(ctx context.Context, a Actor, id string, in domain.FixedHandoffReconfirmRequest) (domain.FixedHandoffPreview, error) {
	var out domain.FixedHandoffPreview
	if err := owner(a); err != nil {
		return out, err
	}
	var c domain.Candidate
	err := w.Service.DB.View(ctx, func(tx *store.Tx) error { var e error; _, c, _, _, e = reconfirmHandoffState(tx, id, in); return e })
	if err != nil {
		return out, err
	}
	main, err := w.Base(ctx)
	if err != nil {
		return out, domain.Fail("repository_unavailable", "无法核对当前主干")
	}
	return domain.FixedHandoffPreview{CandidateID: c.ID, CandidateVersion: c.Version, TaskVersion: in.ExpectedVersion, CurrentMain: main, CandidateMain: c.Main, Commit: c.Commit, Paths: []string{}}, nil
}

func (w *Integrator) ReconfirmFixedHandoff(ctx context.Context, a Actor, key, id string, in domain.FixedHandoffReconfirmRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	action := "task.fixed_handoff_reconfirm." + id
	if raw, found, err := replayMutation(ctx, w.Service, a, key, action, in, nil); err != nil || found {
		return raw, err
	}
	if _, err := gitops.ParseOID(in.ExpectedCurrentMain); err != nil || !reasonValid(in.Reason) {
		return nil, domain.Fail("invalid_input", "需明确核对后的当前主干与原因")
	}
	if !w.publicationMu.TryLock() {
		return nil, domain.Fail("conflict", "中心正在处理发布，请稍后重试")
	}
	defer w.publicationMu.Unlock()
	var t domain.Task
	var c domain.Candidate
	var p domain.Project
	var h fixedHandoffInput
	var publication fixedHandoffPublication
	err := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		var e error
		t, c, p, h, e = reconfirmHandoffState(tx, id, in)
		if e != nil {
			return e
		}
		publication, e = fixedHandoffPublicationState(tx, t, c, p)
		return e
	})
	if err != nil {
		return nil, err
	}
	current, err := w.Base(ctx)
	if err != nil {
		return nil, domain.Fail("repository_unavailable", "无法核对当前主干")
	}
	if current != in.ExpectedCurrentMain {
		return nil, domain.Fail("candidate_changed", "主干再次变化，请重新核对")
	}
	if err = w.verifyFixedHandoffPR(ctx, t, c, p, current, publication); err != nil {
		return nil, err
	}
	return w.Service.mutate(ctx, a, key, action, in, func(tx *store.Tx) (any, error) {
		latest, source, project, record, e := reconfirmHandoffState(tx, id, in)
		if e != nil {
			return nil, e
		}
		observed, e := fixedHandoffPublicationState(tx, latest, source, project)
		if e != nil {
			return nil, e
		}
		if !reflect.DeepEqual(h, record) || !reflect.DeepEqual(publication, observed) || p.PolicyVersion != project.PolicyVersion {
			return nil, domain.Fail("candidate_changed", "交接或发布绑定已变化")
		}
		if publication.Pull != nil && record.Publication.Pull == nil {
			return nil, domain.Fail("conflict", "原交接缺少固定发布绑定")
		}
		if publication.Pull != nil && record.Publication.Pull != nil && (publication.Pull.Number != record.Publication.Pull.Number || publication.Pull.Head != record.Publication.Pull.Head || publication.Pull.Branch != record.Publication.Pull.Branch) {
			return nil, domain.Fail("conflict", "原固定 PR 身份发生变化")
		}
		if publication.Pull == nil && record.Publication.Pull != nil {
			return nil, domain.Fail("conflict", "原固定 PR 绑定缺失")
		}
		pending, e := fixedHandoffReviewPending(tx, id)
		if e != nil {
			return nil, e
		}
		if pending {
			return nil, domain.Fail("conflict", "旧审查撤回尚未确认，请等待")
		}
		// The exact original grant remains unchanged. Keep its historic receipt;
		// only the latest input gains a new confirmed-main receipt.
		record.Receipt.SupersedesID = record.Receipt.ID
		record.Receipt.ID = ID("handoff_reconfirm_")
		record.Receipt.ConfirmedMain = current
		record.Receipt.ExtraRepair = false
		record.Receipt.Reason = in.Reason
		record.Receipt.At = w.Service.Now()
		latest.HoldReason = "paused"
		latest.Version++
		if e = tx.Put("task_fixed_handoff", record.Receipt.ID, record); e != nil {
			return nil, e
		}
		if e = tx.Put("task_fixed_handoff_input", id, record); e != nil {
			return nil, e
		}
		if e = tx.Put("task", id, latest); e != nil {
			return nil, e
		}
		return latest, w.Service.audit(tx, a, "task.fixed_handoff_reconfirmed", id, current+"; "+in.Reason)
	})
}
