import { PRInternalHumanReview } from './PRInternalHumanReview';
import { PRMaterialPreparation, PRPrincipalAssociation } from './PROwnerPreparation';
import { PRViewerAdvisory } from './PRViewerAdvisory';
import { PRFixedCandidateLink } from './PRFixedCandidateLink';
import { useEffect, useState } from 'react';
import type { Snapshot } from '../api.generated';
import type { ApiClient } from '../api/client';
import { PRFilePreview } from './PRFilePreview';
import { PRReviewAuditPane } from './PRReviewAudit';

type Config = { project_id:string; version:number; enabled:boolean; interval_seconds:number; repository:string; repository_id?:number; last_attempt?:string; last_success?:string; next_check?:string; failure_code?:string };
type Review = { id:number; author_id:number; state:string; commit?:string; url:string };
type Comment = { id:number; thread_id:number; author_id:number; kind:string; commit?:string; path?:string; line?:number; updated_at:string; url:string };
type Check = { id?:number; name:string; state:string; app_id:number; url:string };
type Round = { head:string; base:string; observed_at:string; source:string; reviews?:Review[]; comments?:Comment[]; checks?:Check[]; changed_files?:string[]; thread_resolution_verified:boolean };
type Binding = { at:string; actor:string; task_id?:string; node_id?:string; reason:string };
type Card = { id:string; version:number; summary:{ repository_id?:number; head_repository_id?:number; number:number; url:string; title:string; head:string; base:string; head_branch:string; base_branch:string; author_id:number; state:string; draft:boolean; updated_at:string }; binding?:Binding; latest_round?:Round; evidence_counts?:{ reviews:number; comments:number; checks:number; changed_files:number }; evidence_failure?:string; evidence_attempt?:string };
type Inspection = { config:Config; cards:Card[]; adapter_configured:boolean; project_paused:boolean };
type History = { card:Card; rounds:Round[]; bindings:Binding[]; round_next?:number; binding_next?:number };
const time = (value?:string) => value ? new Date(value).toLocaleString() : '未记录';
const oid = (value?:string) => value ? value.slice(0,12) : '未知';
const failureLabels: Record<string,string> = {
  adapter_unconfigured: 'Center 未配置该仓库的本地 GitHub 访问凭据',
  repository_not_configured: '配置的 GitHub 仓库与项目不匹配',
  credentials_invalid: '本地 GitHub 凭据无效',
  access_denied_or_rate_limited: 'GitHub 拒绝读取或限流，保留上次结果',
  rate_limited: 'GitHub 限流，等待退避',
  repository_identity_mismatch: '仓库稳定身份改变，需复核',
  evidence_read_incomplete: '部分证据读取失败，保留上次结果',
  pagination_incomplete: '结果超过当前安全分页边界，不能推断为无问题',
  pr_changed_during_read: '采集期间 PR 已变更，等待重新核对',
  network_or_response_failure: '网络或响应错误，保留上次结果',
};
function failure(value?:string) { return value ? failureLabels[value] ?? '巡检读取失败（'+value+'）' : '无已知读取错误'; }
function sourceLink(url:string,label:string) {
  try { const u=new URL(url); if(u.protocol==='https:'&&u.hostname==='github.com'&&!u.username&&!u.password) return <a href={u.href} target="_blank" rel="noreferrer">{label}</a>; } catch { /* unverified URL not clickable */ }
  return <span>{label}</span>;
}

function RoundView({round}:{round:Round}) {
  const threads = new Map<number,Comment[]>();
  for (const c of round.comments ?? []) { if(c.kind==='inline') threads.set(c.thread_id,[...(threads.get(c.thread_id)??[]),c]); }
  return <section className="panel">
    <p>受审输入 <code>{oid(round.head)}</code> · 目标基线 <code>{oid(round.base)}</code> · {time(round.observed_at)} · {round.source==='center'?'Center 只读巡检':'来源未核实'}</p>
    <p className="muted">评论和标题只作外部材料；未将评论正文、差异正文或审批转换为执行授权。本轮未核验 GitHub 线程解决状态。</p>
    <h4>正式评审事件</h4>
    {(round.reviews??[]).map(r=><p key={r.id}>{sourceLink(r.url,'评审 #'+r.id)} · GitHub 用户 ID {r.author_id} · {r.state} · {oid(r.commit)}</p>)}
    {!round.reviews?.length&&<p>未观察到正式评审记录，不代表批准。</p>}
    <h4>行内线程与相关评论</h4>
    {[...threads].map(([id,comments])=><details key={id}><summary>线程 #{id} · {comments[0]?.path??'路径不可用'}:{comments[0]?.line??'未知行'} · {comments.length} 条记录</summary>
      {comments.map(c=><p key={c.id}>{sourceLink(c.url,'原文 #'+c.id)} · 用户 ID {c.author_id} · {oid(c.commit)} · {time(c.updated_at)}</p>)}
    </details>)}
    {(round.comments??[]).filter(c=>c.kind==='issue').map(c=><p key={c.id}>{sourceLink(c.url,'相关评论 #'+c.id)} · 用户 ID {c.author_id} · {time(c.updated_at)}</p>)}
    <h4>Head SHA 上的检查观察（不等于必需门禁通过）</h4>
    {(round.checks??[]).map((c,index)=><p key={index}>{sourceLink(c.url,c.name)} · {c.state} · {c.app_id?'App '+c.app_id:'legacy status（未核 App）'}</p>)}
    <h4>变更文件</h4>
    <ul>{(round.changed_files??[]).map((f,index)=><li key={index}><code>{f}</code></li>)}</ul>
  </section>;
}

export function PRInspectionPane({client,snapshot}:{client:ApiClient;snapshot:Snapshot}) {
  const [open,setOpen]=useState(false);
  const [status,setStatus]=useState<Inspection>(); const [error,setError]=useState(''); const [busy,setBusy]=useState(false);
  const [interval,setIntervalSeconds]=useState(300); const [selected,setSelected]=useState('');
  const [history,setHistory]=useState<History>(); const [node,setNode]=useState(''); const [task,setTask]=useState(''); const [reason,setReason]=useState('');
  const [query,setQuery]=useState('');
  const refresh=async()=> {
    try { const got=await client.read<Inspection>('/pr-inspection'); if(!got?.config || !Array.isArray(got.cards)) throw new Error('巡检接口尚不可用'); setStatus(got); setError(''); return got; }
    catch(e){setError(e instanceof Error?e.message:'无法读取巡检状态'); return undefined;}
  };
  useEffect(()=>{
    if(!open)return;
    const controller=new AbortController(); let live=true;
    const read=async()=>{ try {const got=await client.read<Inspection>('/pr-inspection',controller.signal);if(!live)return;if(!got?.config||!Array.isArray(got.cards))throw new Error('旧版本或巡检接口不可用');setStatus(got);setError('');} catch(e){if(live&&!controller.signal.aborted)setError(e instanceof Error?e.message:'读取失败，保留上次状态');}};
    void read();const timer=window.setInterval(read,5000);return()=>{live=false;controller.abort();window.clearInterval(timer);};
  },[open,client,snapshot.project?.id]);
  useEffect(()=>{if(status?.config.version!==undefined)setIntervalSeconds(status.config.interval_seconds);},[status?.config.version,status?.config.interval_seconds]);
  const current=status?.cards.find(c=>c.id===selected);
  const evidenceChanged=current?.latest_round?.observed_at;
  const boundNode=current?.binding?.node_id??''; const boundTask=current?.binding?.task_id??'';
  useEffect(()=>{setNode(boundNode);setTask(boundTask);setReason('');},[selected,boundNode,boundTask]);
  useEffect(()=>{
    if(!open||!selected||!current){setHistory(undefined);return;}
    const controller=new AbortController();let live=true;
    client.read<History>('/pr-inspection/'+encodeURIComponent(selected),controller.signal).then(got=>{if(live){setHistory(got);}}).catch(e=>{if(live&&!controller.signal.aborted)setError(e instanceof Error?e.message:'无法读取详情');});return()=>{live=false;controller.abort();};
  },[open,selected,client,current?.version,evidenceChanged]);
  async function mutate(path:string,body:unknown){
    setBusy(true);setError('');
    try{await client.write(path,body);await refresh();}catch(e){setError(e instanceof Error?e.message:'操作未确认');}finally{setBusy(false);}
  }
  if(!snapshot.project)return null;
  const cfg=status?.config;
  const editable=!!cfg && Number.isInteger(interval)&&interval>=60&&interval<=3600;
  return <section className="panel" aria-label="项目 PR 巡检">
    <button aria-expanded={open} onClick={()=>setOpen(v=>!v)}>{open?'收起':'打开'}项目 PR 巡检（只读观测）</button>
    {open&&<>
      <p className="muted">与现有候选审查独立。默认关闭；支持普通、草稿与历史 PR。记录归属不授予开发、推送、合并或返修权限。尚未接入 Runner 独立审查或自动派修。</p>
      {error&&<p role="alert">{error}；上一次已读取结果不会被清空。</p>}
      {cfg&&<>
        <p>状态：{cfg.enabled?'已启用':'已关闭'} · {status.project_paused?'项目暂停':'项目运行'} · {status.adapter_configured?'已配置本地 GitHub 适配器':'本地 GitHub 适配器未配置'}</p>
        <label>巡检周期（秒） <input type="number" min={60} max={3600} value={interval} onChange={e=>setIntervalSeconds(Number(e.target.value))}/></label>
        <div className="actions">
          <button disabled={!editable||busy} onClick={()=>void mutate('/pr-inspection/settings',{expected_version:cfg.version,enabled:!cfg.enabled,interval_seconds:interval})}>{cfg.enabled?'关闭巡检':'启用巡检'}</button>
          <button disabled={!editable||busy||interval===cfg.interval_seconds} onClick={()=>void mutate('/pr-inspection/settings',{expected_version:cfg.version,enabled:cfg.enabled,interval_seconds:interval})}>保存周期</button>
          <button disabled={busy||!cfg.enabled||status.project_paused} onClick={()=>void mutate('/pr-inspection/check',{expected_version:cfg.version})}>立即检查</button>
          <button disabled={busy} onClick={()=>void refresh()}>刷新本地状态</button>
        </div>
        <p>最近读取尝试：{time(cfg.last_attempt)} · 最近成功清单及采集批次：{time(cfg.last_success)} · 下次计划：{time(cfg.next_check)}</p>
        <p>{failure(cfg.failure_code)}</p>
        <label>筛选 PR <input type="search" value={query} onChange={e=>setQuery(e.target.value)} placeholder="编号、标题、分支"/></label>
        <ul>{status.cards.filter(c=>(c.summary.number+' '+c.summary.title+' '+c.summary.head_branch).toLowerCase().includes(query.toLowerCase())).map(c=>{
          const same=c.latest_round?.head===c.summary.head&&c.latest_round?.base===c.summary.base;
          return <li key={c.id}><button aria-pressed={selected===c.id} onClick={()=>setSelected(c.id)}>#{c.summary.number} · {c.summary.title}</button>
            <span> {c.summary.draft?'草稿（仅跟踪）':c.summary.state} · {c.binding?'已记录归属':'待认领'} · {same?(c.evidence_failure?'证据待重新核实':'已观察当前提交'):'当前提交证据待查'}{c.evidence_counts&&' · '+(same?'最近观察':'上一轮观察')+' '+c.evidence_counts.reviews+' 条评审 / '+c.evidence_counts.comments+' 条评论 / '+c.evidence_counts.changed_files+' 个文件'}</span></li>;
        })}</ul>
        {!status.cards.length&&<p>{cfg.last_success?'当前清单未观察到 PR':'尚未完成成功读取，不代表没有 PR'}</p>}
      </>}
      {current&&history&&history.card.id===current.id&&<>
        <h3>{sourceLink(current.summary.url,'PR #'+current.summary.number+' '+current.summary.title)}</h3>
        <p>源分支 <code>{current.summary.head_branch}</code> · 目标分支 <code>{current.summary.base_branch}</code> · Head <code>{oid(current.summary.head)}</code> · Base <code>{oid(current.summary.base)}</code> · {sourceLink(current.summary.url+'/files','在 GitHub 查看差异')}</p>
        <p>PR 作者 GitHub ID：{current.summary.author_id} · {current.binding?'主责节点：'+(snapshot.nodes?.find(n=>n.id===current.binding?.node_id)?.name??current.binding.node_id):'归属不明，待认领'}</p>
        {!(history.card.latest_round?.head===current.summary.head&&history.card.latest_round?.base===current.summary.base)&&<p role="status">已有观察属于旧提交或旧基线；当前提交未核验。</p>}
        {current.evidence_failure&&<p role="status">{failure(current.evidence_failure)}（上次尝试 {time(current.evidence_attempt)}）</p>}
        <label>主责节点（只读归属） <select value={node} onChange={e=>setNode(e.target.value)}><option value="">请选择</option>{snapshot.nodes?.filter(n=>!n.revoked).map(n=><option key={n.id} value={n.id}>{n.name}</option>)}</select></label>
        <label>关联原任务（可选） <select value={task} onChange={e=>setTask(e.target.value)}><option value="">无</option>{snapshot.tasks?.map(t=><option key={t.id} value={t.id}>{t.title}</option>)}</select></label>
        <label>确认原因 <input maxLength={1000} value={reason} onChange={e=>setReason(e.target.value)}/></label>
        <button disabled={!node||!reason.trim()||busy} onClick={()=>void mutate('/pr-inspection/'+encodeURIComponent(current.id)+'/bind',{expected_version:current.version,node_id:node,task_id:task,reason})}>确认归属（不改变任务授权）</button>
        <PRViewerAdvisory key={current.id+":"+current.version} client={client} cardID={current.id} version={current.version} head={current.summary.head} base={current.summary.base}/>
        {cfg&&cfg.project_id===snapshot.project.id&&cfg.repository_id&&<>
          <PRPrincipalAssociation client={client} projectID={snapshot.project.id} projectVersion={snapshot.project.version} policyVersion={snapshot.project.policy_version} configVersion={cfg.version} repositoryID={cfg.repository_id} cardID={current.id} cardVersion={current.version} nodeID={boundNode} previousNodes={history.bindings.map(b=>b.node_id??'')}/>
          <PRMaterialPreparation client={client} projectID={snapshot.project.id} projectVersion={snapshot.project.version} policyVersion={snapshot.project.policy_version} configVersion={cfg.version} repositoryID={cfg.repository_id} cardID={current.id} cardVersion={current.version} head={current.summary.head} base={current.summary.base}
            files={history.card.latest_round?.changed_files??[]} enabled={cfg.enabled&&!status?.project_paused&&!cfg.failure_code&&!current.evidence_failure&&current.summary.state==='open'&&current.summary.repository_id===cfg.repository_id&&current.summary.head_repository_id===cfg.repository_id&&history.card.version===current.version&&history.card.latest_round?.source==='center'&&history.card.latest_round.head===current.summary.head&&history.card.latest_round.base===current.summary.base}/>
        </>}
        <PRReviewAuditPane client={client} cardID={current.id} version={current.version} observedAt={evidenceChanged}/>
        {cfg&&cfg.project_id===snapshot.project.id&&cfg.repository_id&&<PRInternalHumanReview client={client} projectID={snapshot.project.id} repositoryID={cfg.repository_id} policyVersion={snapshot.project.policy_version} configVersion={cfg.version} cardID={current.id} cardVersion={current.version} head={current.summary.head} base={current.summary.base} observedAt={evidenceChanged} enabled={cfg.enabled&&!status?.project_paused&&!cfg.failure_code&&!current.evidence_failure&&current.summary.state==='open'&&!current.summary.draft&&current.summary.repository_id===cfg.repository_id&&history.card.version===current.version}/>}
        <PRFixedCandidateLink client={client} cardID={current.id} cardVersion={current.version}/>
        {history.card.latest_round&&<RoundView round={history.card.latest_round}/>}
        {history.card.latest_round&&<PRFilePreview key={current.id} client={client} cardID={current.id} version={current.version} head={current.summary.head} base={current.summary.base} files={history.card.latest_round.changed_files??[]} enabled={!!cfg?.enabled&&!status?.project_paused&&!current.evidence_failure&&history.card.latest_round.head===current.summary.head&&history.card.latest_round.base===current.summary.base}/>}
        <details><summary>各轮历史（含提交变化与证据变化）</summary>{history.rounds.map((round,index)=><details key={index}><summary>{oid(round.head)} / {oid(round.base)} · {time(round.observed_at)}</summary><RoundView round={round}/></details>)}
        {history.round_next&&<button onClick={()=>{void client.read<History>('/pr-inspection/'+encodeURIComponent(current.id)+'?round_before='+history.round_next).then(page=>setHistory(old=>old?.card.id===current.id?{...old,rounds:[...old.rounds,...page.rounds],round_next:page.round_next}:old)).catch(e=>setError(e instanceof Error?e.message:'读取历史失败'));}}>载入更早审查轮次</button>}</details>
        <details><summary>归属历史</summary>{history.bindings.map((b,index)=><p key={index}>{time(b.at)} · {b.node_id} · {b.task_id??'无任务'} · {b.reason}</p>)}
        {history.binding_next&&<button onClick={()=>{void client.read<History>('/pr-inspection/'+encodeURIComponent(current.id)+'?binding_before='+history.binding_next).then(page=>setHistory(old=>old?.card.id===current.id?{...old,bindings:[...old.bindings,...page.bindings],binding_next:page.binding_next}:old)).catch(e=>setError(e instanceof Error?e.message:'读取历史失败'));}}>载入更早归属</button>}</details>
      </>}
    </>}
  </section>;
}
