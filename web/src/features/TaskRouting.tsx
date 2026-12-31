import { useState, type FormEvent } from 'react';
import type { Node, Snapshot, Task } from '../api.generated';
import type { ApiClient } from '../api/client';
import { Feedback, Field, time } from '../components/ui';
import { useAction } from '../hooks/useAction';
import { deliveryMode } from './NodeDelivery';
import { nodeIdentity, dispatchWaitLabel } from './WorkShares';

export type RoutingFields = { development_node_id?: string; review_node_id?: string; merge_node_id?: string };
export type RoutingSnapshot = { task_lifecycle_routing?: boolean };
type RoutingKey = keyof RoutingFields;
const fields: { key: RoutingKey; title: string; empty: string }[] = [
  { key: 'development_node_id', title: '开发主责节点', empty: '未指定（沿用项目份额或既有派发规则）' },
  { key: 'review_node_id', title: '复核节点', empty: '现有独立复核规则' },
  { key: 'merge_node_id', title: '合并节点', empty: '沿用项目交付策略（Center 或开发主责）' },
];

export function invalidMergeRole(merge: string | undefined, nodeDelivery: boolean, development: string | undefined) {
  if (!merge) return false;
  return nodeDelivery ? merge === 'center' || merge !== development : merge !== 'center';
}

export function RoutingFieldsEditor({ nodes, value, change, lockExistingDevelopment = false, mergeEnabled = false, inheritedDevelopment = '' }: {
  nodes: Node[]; value: RoutingFields; change: (value: RoutingFields) => void; lockExistingDevelopment?: boolean; mergeEnabled?: boolean; inheritedDevelopment?: string;
}) {
  return <fieldset className="selection-set"><legend>任务节点职责</legend>
    <p>指定节点按唯一 ID 保存，不以在线状态或同名主机推断资格；实际领取时仍核验能力、权限和授权。</p>
    {fields.map(({ key, title, empty }) => {
      const current = value[key] ?? '';
      const options = nodes.filter(n => !n.revoked && (key !== 'merge_node_id' || (mergeEnabled && n.id !== 'center' && n.id === (value.development_node_id || inheritedDevelopment))));
      const centerOption = key === 'merge_node_id' && !mergeEnabled;
      return <Field key={key} label={title}><select value={current} onChange={(event) => change({ ...value, [key]: event.target.value })}>
        <option value="" disabled={key === 'development_node_id' && lockExistingDevelopment}>{empty}</option>
        {centerOption && <option value="center">Center（中心代合并）</option>}
        {current && !(centerOption && current === 'center') && !options.some(n => n.id === current) && <option value={current} disabled>{nodeIdentity(current, nodes)}（当前不可选择）</option>}
        {options.map(n => <option key={n.id} value={n.id}>{nodeIdentity(n.id, nodes)}{n.draining || n.disabled_new_work ? '（暂停新工作）' : ''}</option>)}
      </select></Field>;
    })}
    {<small>{mergeEnabled ? '当前自主交付仅支持与开发主责相同的 Runner 合并。' : 'Center 代测代传模式不接受额外 Runner 合并节点。'} 默认保留项目交付方式，不将未配置身份自动视为可合并。</small>}
    <small>复核、自审和仓库审批不是同一权限；实际执行与合并必须满足项目门禁。</small>
  </fieldset>;
}

export function TaskRouting({ task, snapshot, client, refresh, stale }: {
  task: Task & RoutingFields; snapshot: Snapshot & RoutingSnapshot; client: ApiClient; refresh: () => void; stale?: boolean;
}) {
  const original: RoutingFields = {
    development_node_id: task.development_node_id || task.codex_pilot_node_id || task.assigned_node_id || '', review_node_id: task.review_node_id ?? '', merge_node_id: task.merge_node_id ?? '',
  };
  const [draft, setDraft] = useState<RoutingFields>(original);
  const [reason, setReason] = useState('');
  const action = useAction(refresh);
  const nodes = snapshot.nodes ?? [];
  const unsettled = (snapshot.runs ?? []).find(run => run.task_id === task.id && !run.quiescent && ['running','starting','cancel_requested','lost'].includes(run.state));
  const currentHistory = snapshot.runs?.find(run => run.id === task.current_run_id);
  const locked = Boolean(unsettled || task.current_run_id || task.current_candidate_id || task.verification || ['integrated','verified','cancelled'].includes(task.state));
  const mergeEnabled = Boolean(snapshot.project && deliveryMode(snapshot.project) === 'node');
  const changed = Boolean(task.codex_pilot_node_id && draft.development_node_id) || fields.some(({key}) => draft[key] !== original[key]);
  const invalid = invalidMergeRole(draft.merge_node_id, mergeEnabled, draft.development_node_id);
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (locked || stale || !changed || invalid || !reason.trim() || action.busy || (original.development_node_id && !draft.development_node_id)) return;
    await action.execute(() => client.write(`/tasks/${encodeURIComponent(task.id)}/routing`, {
      expected_version: task.version, ...draft, reason: reason.trim(),
    }), '职责绑定决定已提交，等待中心核验与读回。');
  }
  if (!snapshot.task_lifecycle_routing) return null;
  return <section className="form-stack" aria-label="任务职责与换机">
    <h3>任务职责与换机</h3>
    {task.dispatch_wait_reason && !task.work_share_id && <p className="hold">{dispatchWaitLabel(task.dispatch_wait_reason)}；不会自动改派。</p>}
    {fields.map(({key,title,empty}) => <p key={key}>{title}：{key === 'merge_node_id' && original[key] === 'center' ? 'Center（中心代合并）' : original[key] ? nodeIdentity(original[key], nodes) : empty}</p>)}
    {locked ? <div><p className="muted">当前任务仍有执行、候选、中心验证或已完成记录，换机需先核对停止与交接状态。</p>
      {(unsettled || currentHistory) && <p><a href={`#runs?id=${encodeURIComponent((unsettled || currentHistory)!.id)}`}>核对仍关联的原 Run →</a></p>}
      {currentHistory?.quiescent && !unsettled && <p>原 Run 已报告停止，但任务仍保留当前 Run 关联；先完成既有停止或恢复流程，再提交换机决定。</p>}
      {unsettled && <p className="hold">存在未确认静止的历史执行，不允许换机。</p>}</div> :
      <form className="form-stack" onSubmit={submit}>{task.codex_pilot_node_id && <p>确认后将旧固定内测迁移为普通定向任务。既往执行、次数和授权记录保持，不会重置预算。</p>}<RoutingFieldsEditor nodes={nodes} value={draft} change={setDraft} lockExistingDevelopment={Boolean(original.development_node_id || task.generation)} mergeEnabled={mergeEnabled} />
        {invalid && <p className="hold">Center 代测代传时可选 Center；自主交付时必须与开发主责相同，或保留项目交付策略。</p>}
        <Field label="换机或职责调整原因"><textarea value={reason} required onChange={e => setReason(e.target.value)} /></Field>
        <button disabled={stale || !changed || !!invalid || !reason.trim() || action.busy}>确认节点职责变更</button>
        <Feedback {...action} />
      </form>}
    <details><summary>职责变更记录</summary>
      {(snapshot.events ?? []).filter(ev => ev.object_id === task.id && ev.kind === 'task.routing_changed').map(ev => <p key={ev.sequence}>{time(ev.time)} · {ev.actor} · {ev.detail}</p>)}
      <small>以中心审计记录为准。</small>
    </details>
  </section>;
}
