import { useState } from 'react';
import type { ScopeAssessment, Snapshot, Task, Run } from '../api.generated';
import type { Page } from '../App';
import type { ApiClient } from '../api/client';
import { useAction } from '../hooks/useAction';
import { ScopePreviewPanel, useScopePreview, type ScopePreviewSnapshot, type ScopePreviewResponse } from './ScopePreview';
import { Status, Field, Feedback } from '../components/ui';

export function scopeRequests(snapshot: Snapshot, taskId?: string): ScopeAssessment[] {
  return (snapshot.scope_requests ?? []).filter((request) => taskId === undefined || request.task_id === taskId);
}

function canReview(request: ScopeAssessment, task?: Task) {
  return request.state === 'awaiting_owner' || (request.state === 'denied' && task?.hold_reason === 'scope_denied' && task.version === request.task_version)
    || (request.state === 'blocked' && task?.hold_reason === 'scope_requested');
}

function canConfirmDenial(request: ScopeAssessment, task: Task, run?: Run) {
  return !!run && run.id === request.run_id && run.task_id === task.id && run.generation === request.generation
    && task.generation === request.generation && run.authorization_version === request.authorization_version
    && task.authorization_version === request.authorization_version && task.goal_version === request.goal_version
    && task.goal_authorization_version === request.goal_authorization_version
    && run.quiescent && ['stopped','lost'].includes(run.state) && task.state === 'executing'
    && !task.current_run_id && !task.current_candidate_id;
}

export function ScopeRequests({ snapshot, taskId, requests = scopeRequests(snapshot, taskId), navigate, client, refresh, stale }: {
  snapshot: Snapshot & ScopePreviewSnapshot; client?: ApiClient; refresh?: () => void; stale?: boolean; taskId?: string; requests?: ScopeAssessment[]; navigate?: (page: Page, id?: string) => void;
}) {
  function sourceLink(page: Page, id: string, label: string) {
    return <a className="text-button" href={`#${page}?id=${encodeURIComponent(id)}`} onClick={navigate ? (event) => { event.preventDefault(); navigate(page, id); } : undefined}>{label} →</a>;
  }
  return <section className="detail-section scope-requests" aria-label="范围请求历史"><h3>范围请求历史 <span className="count">{requests.length}</span></h3>
    <p className="muted">请求状态不代表范围已获授权；实际授权以任务契约为准。</p>
    {requests.length ? requests.map((request) => <article key={request.id}>
      <details><summary>技术详情</summary><code>{request.id}</code></details> · 请求 v{request.version} <Status value={request.state} />
      {(request as ProposedScope).node_id && <p>原申请节点：<code>{(request as ProposedScope).node_id}</code></p>}
      <p className="preserve-lines">{request.reason}</p>
      <div className="code-list">{(request.paths ?? []).map((path, index) => <code key={index}>{path}</code>)}</div>
      <p>任务 {snapshot.tasks?.find((task) => task.id === request.task_id)?.title || '未命名任务'}</p><details><summary>技术详情：授权</summary><p>任务 {request.task_id} · 契约 v{request.task_version} · 授权 v{request.authorization_version} · 来源 Run 代次 {request.generation}</p>
      <p>目标 v{request.goal_version} · 目标授权 v{request.goal_authorization_version} · 自动化 v{request.automation_version} · 政策 v{request.policy_version}</p></details>
      {sourceLink('runs', request.run_id, '原始 Run')}
      {canReview(request, snapshot.tasks?.find(t => t.id === request.task_id)) && client && refresh && snapshot.tasks?.find(t => t.id === request.task_id) &&
        <ScopeRequestDecision key={`${request.version}:${snapshot.tasks.find(t => t.id === request.task_id)!.version}`} task={snapshot.tasks.find(t => t.id === request.task_id)!}
          request={request} run={snapshot.runs?.find(run => run.id === request.run_id)} client={client} refresh={refresh} stale={stale} previewSupported={snapshot.scope_preview_supported} />}
      {canReview(request, snapshot.tasks?.find(t => t.id === request.task_id)) && (!client || !refresh) && sourceLink('tasks', request.task_id, '打开任务审核范围提议')}
      <ScopePreservation request={request}/>
      {(request as ProposedScope).resolution && <p>Owner 审核理由：{(request as ProposedScope).resolution}</p>}
      {request.state === 'denied' && <p>Owner 已拒绝扩大范围；原有授权保持不变，不代表自动恢复原 Run。</p>}

      {(snapshot.planning_runs ?? []).filter((run) => run.scope_request_id === request.id).map((run) => <div key={run.id}>{sourceLink('planning', run.id, '关联 PlanningRun')} <Status value={run.state} /></div>)}
    </article>) : <p className="muted">暂无范围请求记录。</p>}
  </section>;
}

type Preservation = {
  run_id: string; generation: number; base: string; state: string; manifest_sha256: string;
  changes?: {path:string;status:string;sha256?:string;size?:number}[] | null;
  omitted_count?: number; existing_checks?: {name:string;passed:boolean;exit_code:number}[] | null;
};
type ProposedScope = ScopeAssessment & { proposed_paths?: string[] | null; resolution?: string; node_id?: string; preservation_required?: boolean; preservation?: Preservation | null };

function ScopePreservation({ request }: {request: ProposedScope}) {
  const r = request.preservation;
  if (!r && !request.preservation_required) return null;
  return <section aria-label="原执行差异保全">
    <h4>原执行差异与检查回执</h4>
    {!r ? <p className="hold">原执行保全回执尚未收到，不能确认续接。</p> : <>
      <p>保全状态：{r.state === 'clean' ? '原工作区无改动' : r.state === 'preserved' ? '节点报告已保全' : '部分保全或状态待核对'}</p>
      <p>原执行 <code>{r.run_id}</code> · 代次 {r.generation} · 固定基线 <code>{r.base}</code></p>
      <details><summary>保全差异 · {r.changes?.length ?? 0} 项（不显示内容）</summary>
        {(r.changes ?? []).map(c => <p key={c.path}><code>{c.path}</code> · {{added:'新增',modified:'修改',deleted:'删除'}[c.status] ?? c.status}{c.size !== undefined && ` · ${c.size} 字节`}{c.sha256 && <> · <code>{c.sha256}</code></>}</p>)}
        <p>清单摘要：<code>{r.manifest_sha256}</code></p>
      </details>
      {!!r.omitted_count && <p className="hold">有 {r.omitted_count} 项未保全；此时不得续接。</p>}
      {!!r.existing_checks?.length && <><h5>原有检查记录（不代表新范围通过）</h5>{r.existing_checks.map((c,i)=><p key={i}>{c.name} · {c.passed ? '通过' : '未通过'} · 退出码 {c.exit_code}</p>)}</>}
      <p className="muted">保全不是候选或新授权，内容恢复及原始回执匹配仍由中心和原节点核验。</p>
    </>}
  </section>;
}
function ScopeRequestDecision({ request, task, run, client, refresh, stale, previewSupported }: {
  request: ProposedScope; task: Task; run?: Run; client: ApiClient; refresh: () => void; stale?: boolean; previewSupported?: boolean;
}) {
  const proposed = request.proposed_paths;
  const old = task.allowed_paths ?? [];
  const additions = (proposed ?? []).filter(p => !old.includes(p));
  const removals = old.filter(p => !(proposed ?? []).includes(p));
  const preview = useScopePreview(client, (proposed ?? []).join('\n'), task.id, task.version);
  const [reason, setReason] = useState('');
  const [confirmation, setConfirmation] = useState<boolean | ScopePreviewResponse>(false);
  const confirmed = previewSupported ? Boolean(preview.current && confirmation === preview.current) : confirmation === true;
  const action = useAction(refresh);
  const preservationBlocked = Boolean((request.preservation_required || request.preservation) && (!request.preservation || !['preserved','clean'].includes(request.preservation.state) || request.preservation.omitted_count || request.preservation.run_id !== request.run_id || request.preservation.generation !== request.generation));
  const versionStale = task.version !== request.task_version;
  const blocked = request.state === 'blocked';
  const denied = request.state === 'denied';
  const denyAllowed = (blocked || denied) ? canConfirmDenial(request, task, run) && (blocked || !versionStale) : !versionStale;
  const validPreview = !previewSupported || Boolean(preview.current?.complete && !preview.blocked);
  const canApprove = Boolean(!blocked && proposed?.length && !removals.length && validPreview && confirmed && !preservationBlocked && !stale && !versionStale && reason.trim() && !action.busy);
  function resolve(decision: 'approve'|'deny') {
    if (action.busy || stale || !reason.trim() || (decision === 'deny' && !denyAllowed) || (decision === 'approve' && !canApprove)) return;
    void action.execute(() => client.write(`/scope-requests/${encodeURIComponent(request.id)}/resolve`, {
      expected_version: request.version, expected_task_version: task.version, action: decision, reason: reason.trim(),
    }), '范围决策已提交，等待实际契约及中心回执。');
  }
  return <section className="form-stack" aria-label="Owner 范围审核">
    <h4>{blocked ? 'Leader 或路径检查已阻断：只允许明确拒绝扩大范围' : request.state === 'denied' ? '重新审核此前拒绝的固定范围提议' : 'Leader 范围提议待 Owner 审核'}</h4>
    {preservationBlocked && <p className="hold">保全回执缺失或不完整；不可批准续接。</p>}
    {versionStale && !blocked && <p className="hold">请求绑定的任务版本已变化，等待中心重新核对，不能确认旧提议。</p>}
    <p>当前允许路径：{old.map((p,i) => <code key={i}>{p} </code>)}</p>
    {blocked ? <p className="hold">该申请未形成可批准的正式提议。只能在原 Run 已确认静止且授权仍匹配时，拒绝扩大范围；保留原权限。</p> : proposed?.length ? <>
      <p>提议完整权限：{proposed.map((p,i) => <code key={i}>{p} </code>)}</p>
      <p>新增文件：{additions.length ? additions.map((p,i) => <code key={i}>{p} </code>) : '无'}</p>
      {!!removals.length && <p className="hold">提议移除原范围，不能作为普通扩大范围申请批准：{removals.join('、')}</p>}
      {previewSupported && <ScopePreviewPanel preview={preview} disabled={stale}/>}
      <Field label="我已核对完整范围和新增文件，确认授权此版本"><input type="checkbox" checked={confirmed} disabled={!validPreview || preservationBlocked || !!removals.length || stale} onChange={e=>setConfirmation(e.target.checked ? (previewSupported ? preview.current ?? false : true) : false)}/></Field>
    </> : <p className="hold">缺少正式提议路径，不可批准；请核对原始申请。</p>}
    <Field label="范围审核理由"><textarea value={reason} required onChange={e=>setReason(e.target.value)}/></Field>
    <div className="actions">{!blocked && <button type="button" disabled={!canApprove} onClick={() => resolve('approve')}>{request.state === 'denied' ? '确认重新批准此范围提议' : '批准此范围提议'}</button>}
      {(blocked || denied) && !denyAllowed && <p className="hold">尚未核对原已停止 Run 与当前授权，不可记录拒绝。</p>}
      <button type="button" disabled={stale || !denyAllowed || !reason.trim() || action.busy} onClick={() => resolve('deny')}>{denied ? '再次确认拒绝扩大范围' : '拒绝扩大范围'}</button></div>
    <Feedback {...action}/>
  </section>;
}
