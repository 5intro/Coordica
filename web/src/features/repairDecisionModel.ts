import type { Snapshot, Task, RepairDecision, RepairOption } from '../api.generated';

// Optional additive projection from Center. An old Center does not supply it;
// clients must not infer that a rejected candidate is safe to dispatch again.
export type RepairDecisionOption = RepairOption;
export type RepairDecisionProjection = RepairDecision;
type RepairDecisionSnapshot = Snapshot;

export function repairDecisionFor(snapshot: Snapshot, task?: Task): RepairDecisionProjection | undefined {
  if (!task) return;
  const projection = (snapshot as RepairDecisionSnapshot).repair_decisions?.[task.id];
  if (projection?.task_id === task.id) return projection;
}
export function repairReasonLabel(reason: string): string {
  return ({
    repair_limit_zero: '自动返修上限为零',
    repair_budget_exhausted: '返修次数已用尽',
    time_budget_exhausted: '累计执行时限已用尽',
    repair_available: '待明确恢复原机返修',
    evidence_missing: '外部审查证据不足',
    failure_diagnosis: '失败待诊断',
    authorization_changed: '当前授权或候选不可核验',
    execution_environment: '执行环境不满足',
    stop_unconfirmed: '原执行未确认停止',
    repository_unavailable: '仓库环境不满足',
    inspection_required: '待核对原候选',
  } as Record<string, string>)[reason] ?? '原机返修条件待核对';
}

// The projection and underlying objects must agree with the same snapshot.
// In particular, do not combine an old candidate or old task version with a
// newly returned option even though the resource URLs remain unchanged.
export function repairDecisionCurrent(snapshot: Snapshot, task: Task, p: RepairDecisionProjection): boolean {
  const candidate = snapshot.candidates?.find(c => c.id === p.candidate_id && c.task_id === task.id);
  return p.task_id === task.id
    && p.task_version === task.version
    && p.authorization_version === task.authorization_version
    && p.candidate_id === task.current_candidate_id
    && p.repairs_used === task.repairs
    && p.max_repairs === task.max_repairs
    && p.remaining_repairs === Math.max(0, task.max_repairs - task.repairs)
    && (!p.candidate_id || Boolean(candidate && p.candidate_version === candidate.version && p.candidate_commit === candidate.commit));
}

export const repairOptionAvailable = (p: RepairDecisionProjection, action: string) =>
  Boolean(p.options?.some(o => o.action === action && o.available));

export function repairResumeAvailable(snapshot: Snapshot, task: Task, p: RepairDecisionProjection, stale = false): boolean {
  const candidate = snapshot.candidates?.find(c => c.id === p.candidate_id && c.task_id === task.id);
  const sourceRun = snapshot.runs?.find(r=>r.id===p.source_run_id && r.task_id===task.id);
  const reviewRun = snapshot.runs?.find(r=>r.id===p.review_run_id && r.task_id===task.id);
  return !stale && Boolean(snapshot.project && !snapshot.project.paused)
    && repairDecisionCurrent(snapshot, task, p)
    && p.reason === 'repair_available' && p.authorization_current && p.stop_confirmed
    && p.remaining_repairs > 0 && task.approved_version > 0 && !task.current_run_id && task.reserved_seconds === 0
    && Boolean(task.hold_reason && p.candidate_id && p.candidate_commit && p.review_run_id && p.target_node_id)
    && Boolean(sourceRun && sourceRun.kind === 'implement' && sourceRun.quiescent && sourceRun.state === 'succeeded' && sourceRun.finished_at
       && sourceRun.authorization_version === task.authorization_version && sourceRun.node_id === p.target_node_id)
    && Boolean(reviewRun && reviewRun.kind === 'review' && reviewRun.quiescent && reviewRun.state === 'succeeded' && reviewRun.finished_at
       && reviewRun.authorization_version === task.authorization_version && reviewRun.candidate_id === p.candidate_id && reviewRun.base === p.candidate_commit
       && reviewRun.generation === task.generation)
    && !(snapshot.runs??[]).some(r=>r.task_id===task.id&&!r.quiescent)
    && Boolean(candidate && candidate.state === 'rejected' && candidate.authorization_version === task.authorization_version && candidate.source_run_id === p.source_run_id
       && candidate.review?.run_id === p.review_run_id && candidate.review?.verdict === 'changes_requested')
    && repairOptionAvailable(p, 'resume');
}

export function repairResumeRequest(task: Task, p: RepairDecisionProjection) {
  return {
    expected_version: task.version,
    repair_candidate: {
      candidate_id: p.candidate_id,
      candidate_version: p.candidate_version,
      candidate_commit: p.candidate_commit,
      authorization_version: p.authorization_version,
      review_run_id: p.review_run_id,
      target_node_id: p.target_node_id,
    },
  };
}
