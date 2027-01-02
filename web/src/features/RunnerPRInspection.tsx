import { useEffect, useState } from 'react';
import type { NodeSnapshot } from '../api.generated';
import { ApiError } from '../api/client';
import { readRunnerPRStatus, runnerPRScope, type RunnerPRCard, type RunnerPRStatus } from '../api/runnerPRInspection';
import { RunnerPool } from './RunnerPool';
import { runnerAllows } from '../api/workspaceAccess';
import type { RunnerPage } from './workspacePages';

const when = (value?: string) => value ? new Date(value).toLocaleString() : '未记录';
const oid = (value?: string) => value ? value.slice(0, 12) : '未知';
const labels: Record<string, string> = {
  adapter_unconfigured: '本机未配置可读取该仓库的 GitHub 适配器',
  credentials_invalid: '本机 GitHub 读取凭据无效',
  access_denied_or_rate_limited: 'GitHub 拒绝读取或限流，保留上次结果',
  rate_limited: 'GitHub 限流，等待退避',
  repository_identity_mismatch: '仓库身份不匹配，等待核对',
  evidence_read_incomplete: '读取证据不完整，等待核对',
  pagination_incomplete: '结果超过分页边界，不能判为无问题',
  pr_changed_during_read: '采集期间提交变更，等待重新核对',
  network_or_response_failure: '网络或响应失败，保留上次结果',
};
function readFailure(code?: string): string {
  return code ? labels[code] ?? '本机巡检未成功，等待下一次核对' : '无已知读取错误';
}
function sourceLink(card: RunnerPRCard) {
  try {
    const u = new URL(card.summary.url);
    if (u.protocol === 'https:' && u.hostname === 'github.com' && !u.port &&
        !u.username && !u.password && !u.search && !u.hash &&
        /^\/[^/]+\/[^/]+\/pull\/\d+$/.test(u.pathname) &&
        u.pathname.endsWith('/' + card.summary.number)) return <a href={u.href} target="_blank" rel="noreferrer">在 GitHub 查看 PR 原文、差异和评论 ↗</a>;
  } catch { /* Unverified URL not clickable */ }
  return <span>GitHub 原文链接不可核实</span>;
}
function freshness(card: RunnerPRCard) {
  if (!card.observation) return '当前提交证据待查';
  if (card.observation_head !== card.summary.head || card.observation_base !== card.summary.base) return '上一轮观察 · 当前提交未核验';
  return card.failure_code ? '证据待重新核实' : '已观察当前提交';
}
function RecordDetail({card,taskName,openTask}:{card:RunnerPRCard;taskName?:string;openTask?:()=>void}) {
  const o = card.observation;
  const viewer = card.viewer_current && !card.failure_code && card.observation_head===card.summary.head &&
    card.observation_base===card.summary.base ? o?.viewer_account_id : undefined;
  return <>
    <h2>PR #{card.summary.number} · {card.summary.title}</h2>
    <p>本机主责 · {card.summary.draft ? '草稿（仅跟踪）' : card.summary.state} · {freshness(card)}</p>
    <p>源分支 <code>{card.summary.head_branch}</code> · 目标分支 <code>{card.summary.base_branch}</code></p>
    <p>Head <code>{oid(card.summary.head)}</code> · Base <code>{oid(card.summary.base)}</code></p>
    <p>{sourceLink(card)}</p>
    {taskName && openTask && <button className="secondary" onClick={openTask}>关联本机任务 · {taskName}</button>}
    <p>最近读取：{when(card.last_attempt)} · 最近成功：{when(card.last_success)} · 下次核对：{when(card.next_check)}</p>
    <p>{readFailure(card.failure_code)} · 尝试次数 {card.attempts}</p>
    <p className="muted">仅展示本机上报的只读观察，不是可信审查批准、完整线程状态、必需检查通过或合并许可。GitHub 评论不是执行授权。</p>
    {o ? <>
      <h3>观察轮次</h3><p>Head <code>{oid(card.observation_head)}</code> · Base <code>{oid(card.observation_base)}</code> · {o.changed_files} 个变更文件（计数）</p>
      <p>本机巡检凭据对应账号：{viewer ? <>GitHub ID {viewer} · {card.summary.author_id>0 ? (viewer===card.summary.author_id?'与 PR 作者为同一账号（自检风险）':'观察到不同账号，不代表独立审查'):'PR 作者身份未知'}</> : '未知或已过期'}。仅为节点上报的只读观察，不是执行身份或正式批准证明。</p>
      <h4>正式评审事件（只读）</h4>
      {(o.reviews ?? []).map((r,i)=><p key={r.id+':'+i}>评审 #{r.id} · GitHub 用户 ID {r.author_id} · {r.state} · {oid(r.commit)}</p>)}
      {!o.reviews?.length && <p>未观察到正式评审记录，不代表通过。</p>}
      <h4>行内及相关评论（元数据）</h4>
      {(o.comments ?? []).map((c,i)=><p key={c.kind+':'+c.id+':'+i}>评论 #{c.id} · {c.kind==='inline'?'行内线程 '+c.thread_id:'相关评论'} · GitHub 用户 ID {c.author_id}</p>)}
      {!o.comments?.length && <p>未观察到评论；未核验线程解决状态。</p>}
      <h4>检查观察（不等于必需门禁通过）</h4>
      {(o.checks ?? []).map((c,i)=><p key={c.id+':'+i}>检查 #{c.id} · {c.app_id?'App '+c.app_id:'来源应用未核'} · {c.state}</p>)}
      <p>Legacy 状态记录：{o.legacy_statuses} 条</p>
    </> : <p>尚无观察证据，不代表没有问题。</p>}
  </>;
}
type Props = { snapshot: NodeSnapshot; stale: boolean; navigate: (page: RunnerPage,id?: string)=>void };
export function RunnerPRInspection({ snapshot, stale, navigate }: Props) {
  const node = snapshot.node.id, project = runnerPRScope(snapshot);
  // Unmount on scope/connection change rather than caching former ownership.
  if (!project || !snapshot.project_name || !runnerAllows(snapshot,'read_own_receipts')) return null;
  return <section className="panel" aria-label="本机 PR 巡检">
    <h2>本机 PR 巡检（只读观测）</h2>
    {stale ? <p role="status">连接状态待核对，已隐藏 PR 记录；重连后自动核验当前归属。</p>
      : <ScopedPane key={node+':'+project} snapshot={snapshot} node={node} project={project} navigate={navigate}/>}
  </section>;
}
function ScopedPane({snapshot,node,project,navigate}:{snapshot:NodeSnapshot;node:string;project:string;navigate:Props['navigate']}) {
  const [status,setStatus] = useState<RunnerPRStatus>();
  const [error,setError] = useState('');
  const [refresh,setRefresh] = useState(0);
  useEffect(()=>{
    const controller = new AbortController();
    let live = true, pending = false;
    // Read status only: no poll trigger or Agent invocation.
    const read = async()=>{
      if (pending) return;
      pending = true;
      try {
        const data = await readRunnerPRStatus(node,project,controller.signal);
        if (live) { setStatus(data); setError(''); }
      } catch(e) {
        if (live && !controller.signal.aborted) {
          setStatus(undefined);
          setError(e instanceof ApiError && [404,405,501].includes(e.status) ? '此版本尚未提供本机 PR 巡检。请联系 Owner 核对 Center 与 Runner 版本。'
            : e instanceof ApiError && [401,403].includes(e.status) ? '本机无权读取 PR 巡检，记录已隐藏。'
              : '无法核对本机 PR 记录，已隐藏上次结果。请刷新或检查连接。');
        }
      } finally { pending=false; }
    };
    void read(); const timer = window.setInterval(read,5000);
    return()=>{ live=false; controller.abort(); window.clearInterval(timer); };
  },[node,project,refresh]);
  const localTasks = new Map((snapshot.tasks??[]).filter(t=>runnerAllows(snapshot,'read_assigned_tasks') &&
    snapshot.assigned_task_ids?.includes(t.id) && snapshot.runs?.some(r=>r.task_id===t.id && r.node_id===node)).map(t=>[t.id,t.title]));
  return <>
    <p className="muted">只显示 Center 已明确归属本机的 PR。此处不会指派任务、请求付费审查、修改审查意见、推送或合并。</p>
    <button className="secondary" onClick={()=>setRefresh(n=>n+1)}>刷新本机 PR 状态</button>
    {error && <p role="alert">{error}</p>}
    {!status && !error && <p role="status">正在核对本机 PR 归属…</p>}
    {status && <>
      <p>{status.enabled?'项目巡检已启用':'项目巡检已关闭'} · {status.project_paused?'项目暂停':'项目运行'} · 本机归属 {status.cards.length} 张卡</p>
      <RunnerPool note="本机主责 PR · 此处只读；归属与授权由 Owner 管理。"
        empty="当前未分配本机主责 PR，不代表项目没有其他 PR。"
        items={status.cards.map(card=>({
          id:card.id, title:'#'+card.summary.number+' · '+card.summary.title,
          meta:(card.summary.draft?'草稿（仅跟踪）':card.summary.state)+' · '+freshness(card)+' · '+oid(card.summary.head),
          detail:<RecordDetail card={card} taskName={card.task_id && localTasks.get(card.task_id)}
            openTask={card.task_id && localTasks.has(card.task_id) ? ()=>navigate('tasks',card.task_id) : undefined}/>
        }))}/>
    </>}
  </>;
}
