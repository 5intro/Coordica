import { useState, type FormEvent } from 'react';
import type { BudgetRequest, Run, StopConfirmation, Task, Snapshot } from '../api.generated';
import { MAX_OWNER_TASK_REPAIRS, MAX_OWNER_TASK_RETRIES } from '../api.generated';
import { ApiClient } from '../api/client';
import { Feedback, Field, duration } from '../components/ui';
import { useAction } from '../hooks/useAction';

// During a staged upgrade the generated legacy type may still declare all
// three limits required. This request only serializes changed fields; an absent
// field is intentionally different from a numeric zero.
type BudgetEditRequest = Pick<BudgetRequest, 'expected_version' | 'reason'>
  & Partial<Pick<BudgetRequest, 'budget_seconds' | 'max_repairs' | 'max_retries'>>
  & { clear_time_limit?: boolean };

function timeLimitLabel(seconds: number) {
  return seconds === 0 ? '未设累计时限（0 秒）' : `${duration(seconds)}（${seconds} 秒）`;
}

export function BudgetEditor({ task, client, refresh, onClose }: { task: Task; client: ApiClient; refresh: () => void; onClose: () => void }) {
  const action = useAction(refresh);
  // Hold the reviewed task version and limits through polling. The Center
  // verifies that this original version is still current on submission.
  const [original] = useState(task);
  const trialSingleRun = Boolean(original.codex_pilot_node_id);
  const repairLimit = trialSingleRun ? 0 : MAX_OWNER_TASK_REPAIRS;
  const retryLimit = trialSingleRun ? 0 : MAX_OWNER_TASK_RETRIES;
  const [hoursInput, setHoursInput] = useState(String(original.budget_seconds / 3600));
  const [repairsInput, setRepairsInput] = useState(String(original.max_repairs));
  const [retriesInput, setRetriesInput] = useState(String(original.max_retries));
  const [reason, setReason] = useState('');
  const [clearTimeLimit, setClearTimeLimit] = useState(false);
  const hours = clearTimeLimit ? 0 : Number(hoursInput);
  const budget = Math.round(hours * 3600);
  const maxRepairs = Number(repairsInput);
  const maxRetries = Number(retriesInput);
  const timeChanged = budget !== original.budget_seconds;
  const repairsChanged = maxRepairs !== original.max_repairs;
  const retriesChanged = maxRetries !== original.max_retries;
  const changed = timeChanged || repairsChanged || retriesChanged;
  let issue = '';
  if ((!clearTimeLimit && !hoursInput.trim()) || !Number.isFinite(hours) || hours < 0 || hours > 8760 || (hours > 0 && budget === 0)) {
    issue = '请输入有效的累计时长；0 表示未设累计时限。';
  } else if (timeChanged && budget === 0 && !clearTimeLimit) {
    issue = '解除已有正数时限需要单独勾选确认；仅输入 0 不会解除时限。';
  } else if (timeChanged && budget > 0 && budget < original.used_seconds + original.reserved_seconds) {
    issue = '修改后的正数累计时限不得小于已使用与预留时长之和。';
  } else if (!repairsInput.trim() || !Number.isInteger(maxRepairs) || maxRepairs < 0 || (repairsChanged && (maxRepairs > repairLimit || maxRepairs < original.repairs))) {
    issue = '修改后的修复轮数上限需为 ' + Math.max(0, original.repairs) + ' 至 ' + repairLimit + ' 的整数，且不得小于已用次数。';
  } else if (!retriesInput.trim() || !Number.isInteger(maxRetries) || maxRetries < 0 || (retriesChanged && (maxRetries > retryLimit || maxRetries < original.retries))) {
    issue = '修改后的重试次数上限需为 ' + Math.max(0, original.retries) + ' 至 ' + retryLimit + ' 的整数，且不得小于已用次数。';
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (issue || !changed || !reason.trim()) return;
    const request: BudgetEditRequest = { expected_version: original.version, reason: reason.trim() };
    if (timeChanged) {
      request.budget_seconds = budget;
      if (clearTimeLimit) request.clear_time_limit = true;
    }
    if (repairsChanged) request.max_repairs = maxRepairs;
    if (retriesChanged) request.max_retries = maxRetries;
    if (await action.execute(() => client.write<Task>(`/tasks/${encodeURIComponent(original.id)}/budget`, request), '预算调整已批准；仅记录变更，不会自动恢复执行。')) onClose();
  }
  return <form className="scope-form form-stack" onSubmit={submit}>
    <div className="subheading"><h3>调整预算 · 契约 v{original.version}</h3><button type="button" className="text-button" onClick={onClose}>收起</button></div>
    <p className="muted">已使用 {duration(original.used_seconds)}、修复 {original.repairs} 轮、重试 {original.retries} 次会保留。仅提交已修改的上限，不更改计时开关、原候选或主机；批准后仍需显式恢复被阻断的任务。</p>
    <div className="form-grid">
      <Field label="任务累计预算（小时）"><input name="hours" type="number" required min="0" max="8760" step="any" value={clearTimeLimit ? '0' : hoursInput} disabled={clearTimeLimit} onChange={(event) => setHoursInput(event.target.value)} /></Field>
      <Field label="修复轮数上限"><input name="repairs" type="number" required min="0" max={repairLimit} step="1" disabled={trialSingleRun} value={repairsInput} onChange={(event) => setRepairsInput(event.target.value)} /></Field>
      <Field label="瞬态重试次数上限"><input name="retries" type="number" required min="0" max={retryLimit} step="1" disabled={trialSingleRun} value={retriesInput} onChange={(event) => setRetriesInput(event.target.value)} /></Field>
    </div>
    <p className="muted">累计预算 0 表示未设累计时限；不修改即保留原值。</p>
    {trialSingleRun ? <p className="muted">Codex 内测单次实现任务的修复与重试额度固定为 0，无扩额权限。</p> : <p className="muted">Owner 明确批准后的范围：修复 {Math.max(0, original.repairs)} 至 {repairLimit} 轮，重试 {Math.max(0, original.retries)} 至 {retryLimit} 次。不能低于已经使用的次数。</p>}
    {original.budget_seconds > 0 && <label className="checkbox"><input type="checkbox" checked={clearTimeLimit} onChange={(event) => setClearTimeLimit(event.target.checked)} /> 明确解除已有累计时限（设为 0）</label>}
    <section aria-label="预算变更对比">
      <h4>提交前后对比</h4>
      {issue ? <p className="muted" aria-live="polite">{issue}</p> : <dl className="facts">
        <dt>累计时限</dt><dd>{timeLimitLabel(original.budget_seconds)}{timeChanged ? ` → ${timeLimitLabel(budget)}` : ' · 保留'}</dd>
        <dt>修复上限</dt><dd>已用 {original.repairs} / 剩余 {Math.max(0, maxRepairs - original.repairs)} · {original.max_repairs}{repairsChanged ? ` → ${maxRepairs}` : ' · 保留'}</dd>
        <dt>重试上限</dt><dd>已用 {original.retries} / 剩余 {Math.max(0, maxRetries - original.retries)} · {original.max_retries}{retriesChanged ? ` → ${maxRetries}` : ' · 保留'}</dd>
      </dl>}
    </section>
    <Field label="预算调整理由"><textarea name="reason" required rows={2} value={reason} onChange={(event) => setReason(event.target.value)} /></Field>
    <Feedback {...action} />
    <button className="primary align-end" disabled={action.busy || Boolean(issue) || !changed || !reason.trim()}>批准预算调整</button>
  </form>;
}

export function StopConfirmationForm({ run, client, refresh, onClose, onRecorded }: { run: Run; client: ApiClient; refresh: () => void; onClose: () => void; onRecorded?: () => void }) {
  const action = useAction(refresh);
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const data = new FormData(event.currentTarget);
    const request: StopConfirmation = { expected_version: run.version, evidence: String(data.get('evidence')).trim() };
    if (await action.execute(() => client.write<Run>(`/runs/${encodeURIComponent(run.id)}/confirm-stopped`, request), '已记录停止证据，恢复结果以中心状态为准。')) { onRecorded?.(); onClose(); }
  }
  return <form className="panel form-stack" onSubmit={submit}>
    <div className="subheading"><h2>确认失联进程已停止</h2><button type="button" className="text-button" onClick={onClose}>收起</button></div>
    <details><summary>技术详情</summary><code>{run.id} · v{run.version}</code></details>
    <p className="muted">请先在执行电脑核对进程及其子进程。此确认只释放未知运行占用，已计入的预算会保留。</p>
    <Field label="实际检查证据" hint="记录在哪台电脑、如何确认进程已经静止。"><textarea name="evidence" required rows={3} /></Field>
    <Feedback {...action} />
    <button className="primary align-end" disabled={action.busy}>记录已停止证据</button>
  </form>;
}

// Owner observations and retries remain separate versioned mutations. A successful
// observation never locally manufactures the center's preparation_stopped fact.
export function PreparationRecovery({ task, snapshot, client, refresh }: { task: Task; snapshot: Snapshot; client: ApiClient; refresh: () => void }) {
  const action = useAction(refresh);
  const candidate = snapshot.candidates?.find((item) => item.id === task.current_candidate_id && item.task_id === task.id);
  if (task.verification || task.state !== 'awaiting_integration' || !candidate || candidate.state !== 'rejected' || candidate.commit) return null;
  const source = snapshot.runs?.find((run) => run.id === candidate.source_run_id);
  const quiet = !(snapshot.runs ?? []).some((run) => run.task_id === task.id && !run.quiescent);
  const original = source?.task_id === task.id && source.kind === 'implement' && source.state === 'succeeded' && source.quiescent
    && !!candidate.base && !!candidate.head && source.base === candidate.base && source.head === candidate.head
    && source.authorization_version === task.authorization_version && source.policy_version === snapshot.project?.policy_version
    && source.goal_version === task.goal_version && source.goal_authorization_version === task.goal_authorization_version;
  const authority = task.approved_version > 0 && task.authorization_version > 0 && candidate.authorization_version === task.authorization_version
    && candidate.policy_version === snapshot.project?.policy_version && candidate.baseline_version === task.baseline_version && candidate.baseline_digest === task.baseline_digest;
  const timeAvailable = !snapshot.automation.enforce_time_limits || task.budget_seconds === 0
    || task.used_seconds + task.reserved_seconds < task.budget_seconds;
  const retryable = quiet && !task.current_run_id && original && authority && candidate.preparation_stopped === true
    && task.retries < task.max_retries && timeAvailable
    && ['', 'paused', 'human_decision'].includes(task.hold_reason);
  return <details className="detail-section"><summary>高级恢复 · 候选准备失败</summary>
    <p>仅 Owner 可操作。请在实际执行主机核验准备进程及子进程；此处不会自动判断进程已停止。固定候选的审查或测试拒绝不能通过准备重试处理。</p>
    {candidate.preparation_stopped === true ? <p>中心已记录准备停止事实。</p> : <PreparationStopObservation key={candidate.id} task={task} quiet={quiet} client={client} refresh={refresh} />}

    {!quiet && <p>仍有 Run 未确认静止，请先核验并使用原运行恢复入口。</p>}
    <p>重试要求原始交付材料、授权与政策有效，Run 静止、准备停止有记录，且重试次数未耗尽。显式启用的正数额度也需有剩余。中心仍将校验原材料与全部恢复规则。</p>
    <button className="secondary" disabled={action.busy || !retryable} onClick={() => void action.execute(() => client.write(`/tasks/${encodeURIComponent(task.id)}/retry-integration`, { expected_version: task.version }), '已请求有限准备重试，以中心返回状态为准。')}>重试候选准备</button>
    <Feedback {...action} />
  </details>;
}

function PreparationStopObservation({ task, quiet, client, refresh }: { task: Task; quiet: boolean; client: ApiClient; refresh: () => void }) {
  const action = useAction(refresh);
  const [observedVersion, setObservedVersion] = useState(task.version);
  const [evidence, setEvidence] = useState('');
  async function record(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!quiet || !evidence.trim()) return;
    await action.execute(() => client.write(`/tasks/${encodeURIComponent(task.id)}/confirm-preparation-stopped`, { expected_version: observedVersion, evidence: evidence.trim() }), '已记录准备进程停止观察；请刷新核对中心状态后再重试。');
  }
  return <form className="form-stack" onSubmit={record}>
    <p>观察对应任务契约 v{observedVersion}</p>
    {observedVersion !== task.version && <button type="button" className="text-button" onClick={() => { setObservedVersion(task.version); setEvidence(''); }}>重新核对当前任务版本</button>}
    <Field label="准备进程停止的实际检查证据"><textarea name="evidence" required maxLength={16384} rows={3} value={evidence} onChange={(event) => setEvidence(event.target.value)} /></Field>
    <button className="secondary" disabled={action.busy || !quiet || !evidence.trim()}>记录准备进程已停止观察</button>
    <Feedback {...action} />
  </form>;
}
