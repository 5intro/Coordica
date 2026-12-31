import { useState } from 'react';
import type { PlanningRun, Snapshot, Task } from '../api.generated';
import { ApiClient, ApiError, isWriteReceiptUnconfirmed } from '../api/client';
import { Feedback, Status } from '../components/ui';
import { useAction } from '../hooks/useAction';
import type { TaskApprovalSettings } from './LeaderTaskApprovalSettings';

type Target = { task_id: string; task_version: number; authorization_version: number; contract_digest: string };
type Decision = { task_id: string; expected_version: number; expected_authorization_version: number;
  contract_digest: string; decision: string; reason: string };
type AssessmentRun = PlanningRun & { draft_approval_explicit?: boolean; draft_approval_targets?: Target[] | null;
  pending_result?: (NonNullable<PlanningRun['pending_result']> & { task_approvals?: Decision[] | null }) | null };
type Draft = Task & { leader_approval?: unknown };

function targetOf(run: AssessmentRun, task: Task) {
  return run.draft_approval_targets?.find(target => target.task_id === task.id &&
    target.task_version === task.version && target.authorization_version === task.authorization_version &&
    typeof target.contract_digest === 'string' && /^[a-f0-9]{64}$/.test(target.contract_digest));
}
const activePlanning = (run: PlanningRun) => ['queued', 'running', 'pending_result', 'cancel_requested', 'unknown_live'].includes(run.state);

function eligibility(task: Draft, snapshot: Snapshot, stale: boolean): string {
  const goal = snapshot.planning_document;
  const baseline = snapshot.initialization;
  const settings: TaskApprovalSettings = snapshot.automation;
  if (stale) return '中心状态待更新';
  if (!settings.enabled || settings.auto_approve_tasks !== true) return '系统自动化或 Leader 批准权限关闭';
  if (snapshot.project?.paused !== false) return '项目未允许新活动';
  if (!goal || goal.version < 1 || goal.authorization_version < 1 ||
    goal.approved_version !== goal.version || goal.approved_authorization_version !== goal.authorization_version ||
    ![goal.objective, goal.non_goals, goal.acceptance, goal.architecture, goal.directory_outline].every(value => value.trim()) ||
    !goal.requirement_ids?.length || !goal.allowed_roots?.length) return '目标需要 Owner 确认完整授权';
  if (!baseline || baseline.status !== 'initialized' || baseline.approved_version !== baseline.version ||
    !baseline.digest || baseline.approved_digest !== baseline.digest || !baseline.approved_baseline ||
    !baseline.result?.ready || !snapshot.project.checks?.length) return '当前基线与项目检查尚未确认';
  if (task.state !== 'draft' || task.hold_reason || task.approved_version || task.generation ||
    task.current_run_id || task.current_candidate_id || task.used_seconds || task.reserved_seconds ||
    task.repairs || task.retries || task.scope_continuation || task.codex_pilot_node_id ||
    task.verification || task.leader_approval || task.version < 1 || task.authorization_version < 1)
    return '仅可评估未经执行、未批准、无阻断的新草稿';
  if (!task.requirement_ids?.length || !task.allowed_paths?.length || snapshot.task_scope_issues?.[task.id]) return '先核对草稿的关联需求与授权范围';
  if (task.goal_version && (task.goal_version !== goal.version || task.goal_authorization_version !== goal.authorization_version) ||
    task.baseline_version && (task.baseline_version !== baseline.approved_version || task.baseline_digest !== baseline.approved_digest))
    return '草稿绑定的目标或基线已变化';
  return '';
}

const reasonLabels: Record<string, string> = {
  'Leader result is incomplete or delegated policy no longer authorizes': 'Leader 结果不完整或委托权限已变化',
  'draft version, contract or authorization changed': '草稿版本、契约或授权已变化',
  'draft allowance, dependencies or check inputs not established': '草稿预算、依赖或检查依据未满足',
  'current Owner goal or baseline does not authorize draft': '当前 Owner 目标或基线不授权此草稿',
  'current task admission gate rejected draft': '当前任务准入检查未通过',
  'original draft no longer exists': '原草稿不存在',
};

function RunEvidence({ run, task, snapshot }: { run: AssessmentRun; task: Task; snapshot: Snapshot }) {
  const target = targetOf(run, task);
  const decision = target && run.state === 'succeeded' && run.tree_stopped && run.settled ?
    run.pending_result?.task_approvals?.find(item => item.task_id === task.id &&
      item.expected_version === target.task_version && item.expected_authorization_version === target.authorization_version &&
      item.contract_digest === target.contract_digest) : undefined;
  const prefix = `planning_run=${run.id}; `;
  const deferred = snapshot.events?.find(event => event.object_id === task.id && event.kind === 'task.leader_approval_deferred' &&
    event.actor === 'leader' && event.detail.startsWith(prefix));
  return <article className="detail-section">
    <p><Status value={run.state} /> · <a href={`#planning?id=${encodeURIComponent(run.id)}`}>查看 Leader 评估记录</a></p>
    {activePlanning(run) ? <p>评估待完成；不代表任务已批准。</p> : run.state === 'succeeded' ?
      <p>{decision?.decision === 'defer' && typeof decision.reason === 'string' && decision.reason.length <= 4096 ?
        `Leader 建议暂缓：${decision.reason}` :
        deferred && reasonLabels[deferred.detail.slice(prefix.length)] || '中心没有将此草稿批准；保留人工审批。'}</p> :
      <p>评估未产生可用于当前草稿的批准回执，请核对规划记录。</p>}
  </article>;
}

export function LeaderDraftAssessment({ task, snapshot, client, refresh, stale = false }: {
  task: Draft; snapshot: Snapshot; client: ApiClient; refresh: () => void; stale?: boolean;
}) {
  const action = useAction(refresh);
  const [submittedRun, setSubmittedRun] = useState('');
  const [uncertain, setUncertain] = useState(false);
  const settings: TaskApprovalSettings = snapshot.automation;
  const goal = snapshot.planning_document;
  const runs: AssessmentRun[] = snapshot.planning_runs ?? [];
  const matching = runs.filter(run => targetOf(run, task));
  const notObserved = Boolean(submittedRun && !runs.some(run => run.id === submittedRun));
  const active = runs.some(activePlanning);
  const reason = eligibility(task, snapshot, stale);
  if (task.state !== 'draft' || typeof settings.auto_approve_tasks !== 'boolean') return null;

  async function submit() {
    if (!goal || action.busy || reason || active || notObserved) return;
    if (!window.confirm('使用现有 Leader 工具和模型，对当前草稿的精确版本进行一次规划评估？此操作可能消耗模型额度；没有正式批准回执时仍须 Owner 人工核对。')) return;
    const body = {
      expected_version: goal.version,
      text: '请仅依据当前已授权目标和已确认基线，评估所选草稿契约是否可批准；不得修改范围或新建任务。',
      draft_approval_targets: [{ task_id: task.id, expected_version: task.version, expected_authorization_version: task.authorization_version }],
    };
    await action.execute(async () => {
      try {
        const valid = (value: AssessmentRun) => Boolean(value && typeof value.id === 'string' && value.id &&
          value.document_version === goal.version && value.authorization_version === goal.authorization_version &&
          value.draft_approval_explicit === true && value.draft_approval_targets?.length === 1 && targetOf(value, task));
        const run = await client.write<AssessmentRun>('/planning/evaluate', body, undefined, {}, valid,
          snapshot.project?.id ?? '');
        if (!valid(run)) throw new ApiError('invalid_response', '中心未返回与当前草稿匹配的评估回执。');
        setSubmittedRun(run.id);
        setUncertain(false);
      } catch (error) {
        setUncertain(isWriteReceiptUnconfirmed(error));
        throw error;
      }
    }, '中心已受理精确草稿评估，等待正式决定。');
  }

  return <section className="detail-section" aria-label="将草稿交给 Leader 评估">
    <h3>让 Leader 评估此草稿</h3>
    <p>使用当前 Leader 配置的一次明确规划请求，不自动运行模型，不新建任务或扩大范围。Owner 仍可人工批准。</p>
    {reason && <p className="muted">{reason}，暂不可提交 Leader 评估。</p>}
    {active && <p role="status">中心已有待处理规划，请核对或等待其结束。</p>}
    {notObserved && <p role="status">已取得评估回执，等待中心状态更新。<a href={`#planning?id=${encodeURIComponent(submittedRun)}`}>查看 Leader 评估记录</a></p>}
    {uncertain && !matching.length && <p role="status">上次请求回执未确认；重试同一草稿请求将复用原请求标识，不新增模型轮次。</p>}
    <button type="button" className="secondary" disabled={!!reason || active || notObserved || action.busy}
      onClick={() => void submit()}>{uncertain && !matching.length ? '重试核对 Leader 评估请求' : '交给 Leader 评估'}</button>
    {matching.slice(0, 5).map(run => <RunEvidence key={run.id} run={run} task={task} snapshot={snapshot} />)}
    <Feedback {...action} />
  </section>;
}
