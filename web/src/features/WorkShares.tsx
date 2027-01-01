import { useState, type FormEvent } from 'react';
import type { Node, Snapshot, Task } from '../api.generated';
import type { ApiClient } from '../api/client';
import { Empty, Feedback, Field, platformLabel, time } from '../components/ui';
import { useAction } from '../hooks/useAction';
import { ContinuousPlanning } from './ContinuousPlanning';

export type WorkShare = {
  id: string; version: number; title: string; node_id?: string; proposed_node_id?: string;
  confirmed: boolean; created_at: string; updated_at: string;
  handoffs?: { from_node_id?: string; to_node_id?: string; reason: string; state: string; created_at: string }[] | null;
};
export type ShareSnapshot = { work_shares?: WorkShare[] | null; work_share_routing?: boolean };
export function workShareSupported(snapshot: ShareSnapshot) {
  return snapshot.work_share_routing === true || Array.isArray(snapshot.work_shares);
}
export type SharedTask = Task & {
  work_share_id?: string; parent_task_id?: string; dispatch_wait_reason?: string; assigned_node_id?: string;
};

const waitLabels: Record<string, string> = {
  unassigned_share: '尚未分配工作份额', unconfirmed_share: '等待 Owner 确认份额',
  unbound_node: '份额尚未绑定主责节点', revoked_node: '主责节点授权已撤销',
  offline_node: '等待主责节点上线', incompatible_node: '主责节点能力或配置不满足任务要求',
  execution_preflight_required: '主责节点执行预检未通过，等待节点核验',
  node_delivery_unavailable: '主责节点缺少与项目匹配的自主交付配置，等待核验',
  repository_unavailable:'等待仓库网络恢复，不会重新派发', dependency_pending: '等待前置任务完成', node_disabled: '主责节点暂停领取',
};

export function dispatchWaitLabel(reason?: string) {
  return reason ? waitLabels[reason] ?? `等待中心确认（${reason}）` : '';
}

export function nodeIdentity(id: string | undefined, nodes: Node[]) {
  if (!id) return '未绑定';
  const node = nodes.find((n) => n.id === id);
  return node ? `${node.name} · ${platformLabel(node.platform)} · ${node.id}${node.revoked ? '（已撤销）' : ''}` : `未找到节点 · ${id}`;
}

function NodeOptions({ nodes, selected }: { nodes: Node[]; selected?: string }) {
  return <><option value="">未绑定（等待）</option>
    {selected && !nodes.some((node) => node.id === selected && !node.revoked) && <option value={selected} disabled>{nodeIdentity(selected, nodes)}</option>}
    {nodes.filter((n) => !n.revoked).map((n) => <option key={n.id} value={n.id}>{nodeIdentity(n.id, nodes)}</option>)}</>;
}

type Props = { snapshot: Snapshot & ShareSnapshot; client: ApiClient; refresh: () => void; snapshotStale?: boolean };

export function WorkShares({ snapshot, client, refresh, snapshotStale }: Props) {
  const shares = snapshot.work_shares ?? [];
  const nodes = snapshot.nodes ?? [];
  const action = useAction(refresh);
  const [title, setTitle] = useState('');
  const [node, setNode] = useState('');
  async function create(event: FormEvent) {
    event.preventDefault();
    if (snapshotStale || !title.trim() || action.busy) return;
    if (await action.execute(() => client.write('/work-shares', { title: title.trim(), ...(node ? { node_id: node } : {}) }), '工作份额已保存。')) {
      setTitle(''); setNode('');
    }
  }
  if (!workShareSupported(snapshot)) return <div className="panel"><Empty title="中心尚未提供工作份额数据">请核对中心运行版本。此处不会尝试旧版不支持的分配操作。</Empty></div>;
  const availableNodes = nodes.filter((n) => !n.revoked).length;
  return <section className="form-stack" aria-label="项目工作份额">
    <div className="panel form-stack">
      <h2>工作份额与主责节点</h2>
      <p>份额按主责节点 ID 定向派发。未分配、离线、未授权或能力不符的任务会等待，不会转给其他节点。</p>
      <p>创建首个工作份额后，普通未归属份额的实现任务将等待 Owner 分配；旧固定内测与中心专属验证任务沿用原规则。</p>
      <p>当前 {shares.length} 个份额 · {availableNodes} 个未撤销节点（不代表在线或可执行）。</p>
      {shares.length > availableNodes && <p className="hold">工作份额多于未撤销节点；未绑定的份额将保留等待，系统不会自动改派。</p>}
      <form className="form-stack" onSubmit={create}>
        <Field label="新增份额名称"><input required value={title} onChange={(e) => setTitle(e.target.value)} /></Field>
        <Field label="新增份额主责节点"><select value={node} onChange={(e) => setNode(e.target.value)}><NodeOptions nodes={nodes} selected={node}/></select></Field>
        <button disabled={action.busy || snapshotStale || !title.trim()}>建立工作份额</button>
        <Feedback {...action} />
      </form>
    </div>
    <ContinuousPlanning snapshot={snapshot} client={client} refresh={refresh} snapshotStale={snapshotStale} />
    {shares.map((share) => <ShareBinding key={`${share.id}:${share.version}`} share={share} snapshot={snapshot} client={client} refresh={refresh} snapshotStale={snapshotStale} />)}
  </section>;
}

function ShareBinding({ share, snapshot, client, refresh, snapshotStale }: Props & { share: WorkShare }) {
  const nodes = snapshot.nodes ?? [];
  const tasks = (snapshot.tasks ?? []) as SharedTask[];
  const members = tasks.filter((t) => t.work_share_id === share.id);
  const [node, setNode] = useState(share.proposed_node_id ?? share.node_id ?? '');
  const [reason, setReason] = useState('');
  const action = useAction(refresh);
  const hasRun = members.some((t) => !['integrated', 'verified', 'cancelled'].includes(t.state) && Boolean(t.current_run_id || t.current_candidate_id || t.codex_pilot_node_id));
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (action.busy || snapshotStale || hasRun || !reason.trim()) return;
    await action.execute(() => client.write(`/work-shares/${encodeURIComponent(share.id)}/bind`, {
      expected_version: share.version, node_id: node, reason: reason.trim(),
    }), '绑定决定已提交，等待中心读回。');
  }
  return <article className="panel form-stack">
    <h3>{share.title}</h3><small>份额 {share.id} · v{share.version} · {members.length} 项任务</small>
    <p>当前主责：{nodeIdentity(share.node_id, nodes)} · {share.confirmed ? '已确认' : '待确认'}</p>
    {share.proposed_node_id && !share.confirmed && <p>Leader 提议：{nodeIdentity(share.proposed_node_id, nodes)}</p>}
    {members.map((t) => <div key={t.id}><a href={`#tasks?id=${encodeURIComponent(t.id)}`}>{t.title}</a>{t.dispatch_wait_reason && <small> · {dispatchWaitLabel(t.dispatch_wait_reason)}</small>}</div>)}
    {hasRun && <p className="hold">当前有执行或候选记录待处理；先确认安全交接，再调整绑定。中心仍会核验停止证据。</p>}
    <form className="form-stack" onSubmit={submit}>
      <Field label="确认或调整主责节点"><select value={node} onChange={(e) => setNode(e.target.value)}><NodeOptions nodes={nodes} selected={node}/></select></Field>
      <Field label="绑定或转派原因"><textarea required value={reason} onChange={(e) => setReason(e.target.value)} /></Field>
      <button disabled={action.busy || snapshotStale || hasRun || !reason.trim()}>{share.confirmed ? '确认调整主责节点' : '确认 Leader 提议或调整'}</button>
      <Feedback {...action} />
    </form>
    <details><summary>交接历史 · {share.handoffs?.length ?? 0}</summary>
      {(share.handoffs ?? []).map((h, i) => <p key={i}>{time(h.created_at)} · {nodeIdentity(h.from_node_id, nodes)} → {nodeIdentity(h.to_node_id, nodes)} · {h.state === 'confirmed_stopped' ? '已确认停止并交接' : h.state}。原因：{h.reason}</p>)}
    </details>
  </article>;
}

export function TaskWorkShare({ task, snapshot, client, refresh, snapshotStale }: Props & { task: SharedTask }) {
  const shares = snapshot.work_shares;
  const nodes = snapshot.nodes ?? [];
  const [shareID, setShareID] = useState(task.work_share_id ?? '');
  const [reason, setReason] = useState('');
  const action = useAction(refresh);
  if (!shares?.length && !task.work_share_id) return null;
  const parent = snapshot.tasks?.find((t) => t.id === task.parent_task_id);
  const locked = Boolean(task.codex_pilot_node_id || task.current_run_id || task.current_candidate_id || ['integrated', 'verified', 'cancelled'].includes(task.state));
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (locked || snapshotStale || action.busy || shareID === (task.work_share_id ?? '') || !reason.trim()) return;
    await action.execute(() => client.write(`/tasks/${encodeURIComponent(task.id)}/work-share`, {
      expected_version: task.version, work_share_id: shareID, reason: reason.trim(),
    }), '任务归属决定已提交，等待中心读回。');
  }
  return <section className="form-stack" aria-label="任务定向派发">
    <h3>定向派发</h3>
    <p>工作份额：{shares?.find((s) => s.id === task.work_share_id)?.title ?? task.work_share_id ?? '未分配'}</p>
    <p>主责节点：{nodeIdentity(task.assigned_node_id, nodes)}</p>
    {task.parent_task_id && <p>父任务：<a href={`#tasks?id=${encodeURIComponent(task.parent_task_id)}`}>{parent?.title ?? task.parent_task_id}</a></p>}
    {task.dispatch_wait_reason && <p className="hold">{dispatchWaitLabel(task.dispatch_wait_reason)}；不会自动改派。</p>}
    <form className="form-stack" onSubmit={submit}>
      <Field label="任务归属份额"><select value={shareID} onChange={(e) => setShareID(e.target.value)}><option value="">未分配（等待）</option>{shares?.map((s) => <option key={s.id} value={s.id}>{s.title} · {nodeIdentity(s.node_id, nodes)}</option>)}</select></Field>
      <Field label="归属调整原因"><textarea required value={reason} onChange={(e) => setReason(e.target.value)} /></Field>
      <button disabled={locked || snapshotStale || action.busy || !reason.trim() || shareID === (task.work_share_id ?? '')}>确认任务归属</button><Feedback {...action} />
    </form>
    <details><summary>近期任务归属历史</summary>
      {(snapshot.events ?? []).filter((e) => e.kind === 'task.work_share_changed' && e.object_id === task.id).map((e) => <p key={e.sequence}>{time(e.time)} · {e.actor} · {e.detail}</p>)}
      <small>完整历史可在审计记录核对。</small>
    </details>
    {locked && <small>任务已有执行或候选记录，需由中心核对停止、历史和交接状态。</small>}
  </section>;
}
