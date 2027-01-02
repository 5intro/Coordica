import {useEffect,useState,type FormEvent} from 'react';
import type {Snapshot,WorkShare,PlanningRun,ContinuousPlanningAuthorization,ContinuousPlanningAuthorizationStatus,ContinuousPlanningAuthorizationRequest} from '../api.generated';
import type {ApiClient} from '../api/client';
import {messageOf} from '../api/client';
import {Field,Feedback} from '../components/ui';
import {useAction} from '../hooks/useAction';

// The Owner-only API is additive; the runtime projection, not local UI
// inference, determines whether a planning event may be created.
type Authorization=ContinuousPlanningAuthorization;
type PlanningStatus=ContinuousPlanningAuthorizationStatus;
type BoundRun=PlanningRun;

const labels:Record<string,string>={
 no_goal:'尚无已批准目标',unauthorized:'未授权持续规划',unbound:'工作份额尚未确认或绑定',offline:'等待原机上线',dependencies:'等待前置验收',already_covered:'已有任务覆盖',completed:'职责已完成',paused:'项目已暂停',revoked:'授权已撤销',in_flight:'等待在途任务',evidence:'等待原候选证据核对',ready:'具备规划条件',planning:'正在规划',stale:'授权版本需重新核对',authorized:'已确认规划授权',awaiting_approval:'等待任务审批',repair_or_evidence:'等待返修或证据核对',
 planning_authorization_missing:'尚未授权持续规划',planning_authorization_revoked:'授权已撤销',planning_authorization_changed:'授权版本已变化',planning_goal_changed:'目标授权已经变化',planning_baseline_changed:'项目基线已变化',planning_share_changed:'原工作份额已变化',planning_share_unbound:'原工作份额未绑定',planning_node_revoked:'主责节点已撤销',planning_requirement_changed:'授权需求版本已变化',planning_predecessor_changed:'前置任务授权已变化',planning_policy_changed:'项目策略已经变化',planning_test_policy_changed:'验收策略已经变化',planning_requirements_changed:'需求授权已变化',baseline_changed:'项目基线已变化',requirement_change:'等待需求变更处理',node_disabled:'原机暂停接收工作',environment:'执行环境未就绪',event_consumed:'该规划事件已处理',stop_evidence:'确认原执行停止',acceptance_pending:'等待前阶段验收',scope_conflict:'与其他工作份额范围重叠',budget:'规划额度不足',scope:'范围授权不满足',invalid_path:'路径不合法'
};
const displayStatus=(state:string)=>labels[state]??'等待中心核对';
function useStatus(client:ApiClient,open:boolean,projectId:string){
 const [page,setPage]=useState<{projectId:string;rows:PlanningStatus[];readAt:number}>();
 const [error,setError]=useState('');
 const [revision,setRevision]=useState(0);
 const [busy,setBusy]=useState(false);
 useEffect(()=>{
  if(!open)return;
  const stop=new AbortController();
  let timer:ReturnType<typeof setTimeout>|undefined;
  async function load(){
   setBusy(true);
   try {
    const data=await client.read<PlanningStatus[]>('/continuous-planning',stop.signal);
    if(stop.signal.aborted)return;
    if(!Array.isArray(data)||data.some(r=>!r.authorization||typeof r.status!=='string'))throw Error('中心未提供兼容的持续规划状态。');
    setPage({projectId,rows:data,readAt:Date.now()});setError('');
   }catch(e){if(!stop.signal.aborted)setError(messageOf(e));}
   finally{if(!stop.signal.aborted){setBusy(false);timer=setTimeout(load,10000);}}
  }
  void load();
  return()=>{stop.abort();if(timer)clearTimeout(timer);};
 },[client,open,projectId,revision]);
 const current=page?.projectId===projectId?page:undefined;
 return {rows:current?.rows,readAt:current?.readAt,error,busy,reload:()=>setRevision(x=>x+1)};
}

export function ContinuousPlanning({snapshot,client,refresh,readOnly=false,snapshotStale=false}:{snapshot:Snapshot;client:ApiClient;refresh:()=>void;readOnly?:boolean;snapshotStale?:boolean}){
 const [open,setOpen]=useState(false);
 const [editing,setEditing]=useState<string>();
 const {rows,readAt,error,busy,reload}=useStatus(client,open,snapshot.project?.id??'');
 const shares=snapshot.work_shares??[];
 if(!snapshot.project||(!snapshot.work_share_routing&&!Array.isArray(snapshot.work_shares)))return null;
 const listedShares:WorkShare[]=[...shares,...(rows??[]).filter(r=>!shares.some(sh=>sh.id===r.authorization.work_share_id)).map(r=>({
  id:r.authorization.work_share_id,title:'已不在当前份额列表 · '+r.authorization.work_share_id,version:r.authorization.work_share_version,
  node_id:r.authorization.node_id,confirmed:false,created_at:'',updated_at:''
 }))];
 return <section className="panel form-stack" aria-label="项目持续规划">
  <div className="subheading"><h3>持续规划 · 原机职责</h3><button className="secondary" type="button" onClick={()=>{setOpen(v=>!v);setEditing(undefined);}}>{open?'收起规划状态':'查看持续规划'}</button></div>
  <p>仅 Owner 确认的版本化规则生效。历史消息、Leader 建议不等于授权；下一阶段仍需独立任务契约；在系统自动化中另行授权 Leader 自动批准后，可按现有规则自动进入待领取，否则等待 Owner 审批。</p>
  {open&&<><button className="text-button" disabled={busy} onClick={reload}>刷新持续规划状态</button>{busy&&<p>正在读取中心状态…</p>}{readAt&&<small>最近成功核对：{new Date(readAt).toLocaleTimeString()}</small>}{error&&<p className="hold" role="alert">{error} 上次记录仅供参考；不会根据历史消息自行启用。</p>}
   {rows&&listedShares.map(share=>{
    const row=rows.find(v=>v.authorization.work_share_id===share.id);
    const a=row?.authorization;
    const planningRun=row?.run_id;
    const authorityCurrent=!!a?.enabled&&row?.authorization_current===true&&!error;
    return <article key={share.id} className="detail-section form-stack">
     <h4>{share.title}</h4><p>主责节点：{share.node_id||'未绑定'} · 份额 v{share.version}</p>
     <p>授权：{!a?.version?'未授权':!a.enabled?'Owner 已撤销':authorityCurrent?'当前有效（不代表已就绪）':'旧授权或当前状态未核实'}{a&&a.version>0&&` · v${a.version}`}</p><p>规划状态：{row?displayStatus(row.status):'未记录'}</p>
     {row?.reason&&<p>{row.reason}</p>}{row?.next_step&&<p>下一步：{row.next_step}</p>}
     {a&&a.version>0&&<details><summary>{authorityCurrent?'当前 Owner 已确认的规则与边界':'历史授权规则（不可作为当前规划依据）'}</summary><p className="preserve-lines">{a.rules||'没有额外规则'}</p><p>原目标 v{a.goal_version} / 授权 v{a.goal_authorization_version} · 基线 v{a.baseline_version} · 份额 v{a.work_share_version}</p><p>路径：{(a.allowed_paths??[]).join('、')}</p><p>需求：{(a.requirement_ids??[]).map(id=>snapshot.requirements?.find(r=>r.id===id)?.title??id).join('、')}</p></details>}
     {planningRun&&<a href={'#planning?id='+encodeURIComponent(planningRun)}>查看原规划回执 →</a>}
     {(row?.remaining_requirement_ids??[]).length>0&&<p>待覆盖：{row!.remaining_requirement_ids!.map(id=>snapshot.requirements?.find(r=>r.id===id)?.title??id).join('、')}</p>}
     {(snapshot.planning_runs??[]).some(r=>(r as BoundRun).continuous_planning?.work_share_id===share.id)&&<PlanningRunHistory shareID={share.id} snapshot={snapshot}/>}
     {a&&a.version>0&&<PlanningHistory shareID={share.id} version={a.version} projectID={snapshot.project!.id} client={client}/> }
     {readOnly?<a href="#tasks?id=shares">前往工作份额管理审批授权</a>:<><button type="button" className="secondary" disabled={snapshotStale||!!error||editing===share.id} onClick={()=>setEditing(share.id)}>{a?.enabled?'核对并修订授权':'确认持续规划授权'}</button>
      {editing===share.id&&<AuthorizationEditor key={snapshot.project?.id+':'+share.id} share={share} current={a} eligibleRequirements={row?.eligible_requirement_ids??[]} eligiblePredecessors={row?.eligible_predecessor_task_ids??[]} snapshot={snapshot} client={client} stale={snapshotStale||!!error} done={()=>{setEditing(undefined);reload();refresh();}} cancel={()=>setEditing(undefined)} />}</>}
    </article>;
   })}
  </>}
 </section>;
}

function PlanningRunHistory({shareID,snapshot}:{shareID:string;snapshot:Snapshot}){
 const runs=(snapshot.planning_runs??[]).filter(r=>(r as BoundRun).continuous_planning?.work_share_id===shareID) as BoundRun[];
 return <details><summary>实际规划及任务记录 · {runs.length}</summary>
 {runs.map(r=><article key={r.id} className="detail-section"><p>授权 v{r.continuous_planning?.authorization_version} · 原机 {r.continuous_planning?.node_id} · 规划 {r.state}</p>
 <a href={'#planning?id='+encodeURIComponent(r.id)}>规划 Run {r.id}</a>
 {(r.task_ids??[]).map(id=>{
  const t=snapshot.tasks?.find(x=>x.id===id);
  return <p key={id}><a href={'#tasks?id='+encodeURIComponent(id)}>{t?.title??id}</a> · {t?t.approved_version===0?'待审批':t.current_run_id?'存在执行记录 · '+t.state:t.state:'当前快照未包含任务'}{t?.current_run_id&&<> · <a href={'#runs?id='+encodeURIComponent(t.current_run_id)}>原执行</a></>}</p>;
 })}
 </article>)}</details>;
}

function PlanningHistory({shareID,version,projectID,client}:{shareID:string;version:number;projectID:string;client:ApiClient}){
 const [open,setOpen]=useState(false);
 const [rows,setRows]=useState<Authorization[]>();
 const [error,setError]=useState('');
 useEffect(()=>{
  if(!open)return;
  const abort=new AbortController();
  setRows(undefined);setError('');
  client.read<Authorization[]>('/continuous-planning/'+encodeURIComponent(shareID)+'/history',abort.signal)
    .then(result=>{if(!abort.signal.aborted){if(Array.isArray(result))setRows(result);else setError('历史响应不兼容');}})
    .catch(e=>{if(!abort.signal.aborted)setError(messageOf(e));});
  return()=>abort.abort();
 },[client,shareID,version,projectID,open]);
 return <details onToggle={e=>setOpen(e.currentTarget.open)}><summary>规划授权版本历史</summary>
 {open&&(error?<p role="alert">{error}</p>:!rows?<p>读取历史…</p>:!rows.length?<p>尚无历史授权版本。</p>:rows.map(a=><article key={a.version}><p>v{a.version} · {a.enabled?'当时确认':'当时撤销'} · 主责 {a.node_id||'未绑定'}</p><p>原目标 v{a.goal_version} / 授权 v{a.goal_authorization_version} · 原基线 v{a.baseline_version} · 原策略 v{a.policy_version} · 检查策略 v{a.test_policy_version}</p><p>记录者：{a.owner_id||'未记录'} · {a.updated_at?new Date(a.updated_at).toLocaleString():'时间未记录'}</p><p>原因：{a.reason}</p><p className="preserve-lines">{a.rules}</p><p>原范围：{(a.allowed_paths??[]).join('、')}</p></article>))}
 </details>;
}

function currentContext(snapshot:Snapshot,share:WorkShare,eligibleRequirements:string[],eligiblePredecessors:string[]){
 const d=snapshot.planning_document, b=snapshot.initialization, p=snapshot.project;
 const requirements=(snapshot.requirements??[]).filter(r=>eligibleRequirements.includes(r.id)&&(!r.state||r.state==='active'));
 const tasks=(snapshot.tasks??[]).filter(t=>eligiblePredecessors.includes(t.id)&&t.approved_version>0&&t.authorization_version>0);
 const fences={expected_work_share_version:share.version,expected_node_id:share.node_id??'',expected_goal_version:d?.version??0,expected_goal_authorization_version:d?.authorization_version??0,expected_baseline_version:b?.approved_version??0,expected_baseline_digest:b?.approved_digest??'',expected_policy_version:p?.policy_version??0,expected_test_policy_version:p?.test_policy_version??0};
 const requirementRevisions=Object.fromEntries(requirements.map(r=>[r.id,Math.max(1,r.content_revision??1)]));
 const taskAuthorizations=Object.fromEntries(tasks.map(t=>[t.id,t.authorization_version]));
 const context=JSON.stringify({fences,requirementRevisions,taskAuthorizations});
 const ready=!!(share.confirmed&&share.node_id&&d&&d.status==='admitted'&&d.approved_version===d.version&&d.approved_authorization_version===d.authorization_version&&d.admitted_document_version===d.version&&d.admitted_authorization_version===d.authorization_version&&b?.status==='initialized'&&b.approved_version===b.version&&b.approved_digest&&b.approved_digest===b.digest);
 return {fences,requirements,tasks,requirementRevisions,taskAuthorizations,context,ready};
}

function AuthorizationEditor({share,current,eligibleRequirements,eligiblePredecessors,snapshot,client,stale,done,cancel}:{share:WorkShare;current?:Authorization;eligibleRequirements:string[];eligiblePredecessors:string[];snapshot:Snapshot;client:ApiClient;stale?:boolean;done:()=>void;cancel:()=>void}){
 const currentState=currentContext(snapshot,share,eligibleRequirements,eligiblePredecessors);
 const [observed]=useState(()=>currentState.context);
 const [observedVersion]=useState(current?.version??0);
 const [requirements,setRequirements]=useState(current?.requirement_ids??[]);
 const [predecessors,setPredecessors]=useState(current?.predecessor_task_ids??[]);
 const [paths,setPaths]=useState((current?.allowed_paths??[]).join('\n'));
 const [rules,setRules]=useState(current?.rules??'');
 const [reason,setReason]=useState('');
 const action=useAction(()=>{});
 const changed=observed!==currentState.context||(current?.version??0)!==observedVersion||stale;
 const scope=paths.split(/\r?\n/).map(s=>s.trim()).filter(Boolean);
 const valid=currentState.ready&&!changed&&requirements.length>0&&requirements.length<=64&&scope.length>0&&scope.length<=64&&predecessors.length<=64&&requirements.every(id=>id in currentState.requirementRevisions)&&predecessors.every(id=>id in currentState.taskAuthorizations);
 async function save(event:FormEvent){
  event.preventDefault();
  if(!valid||!rules.trim()||!reason.trim()||action.busy)return;
  if(!window.confirm('确认当前原机、目标、基线、需求及路径范围？这仅授权提出后续阶段；任务仍按现有独立审批策略处理。'))return;
  const req={expected_version:observedVersion,enabled:true,...currentState.fences,
   expected_requirement_revisions:Object.fromEntries(requirements.map(id=>[id,currentState.requirementRevisions[id]])),
   expected_predecessor_authorization_versions:Object.fromEntries(predecessors.map(id=>[id,currentState.taskAuthorizations[id]])),
   requirement_ids:requirements,allowed_paths:scope,predecessor_task_ids:predecessors,rules:rules.trim(),reason:reason.trim()} satisfies ContinuousPlanningAuthorizationRequest;
  if(await action.execute(()=>client.write('/continuous-planning/'+encodeURIComponent(share.id),req),'已提交授权，请核对中心实际记录。'))done();
 }
 async function revoke(){
  if(!current?.enabled||!reason.trim()||stale||current.version!==observedVersion||action.busy||!window.confirm('撤销此份额的持续规划授权？已批准任务及历史不被删除，待规划仍受中心版本约束。'))return;
  if(await action.execute(()=>client.write('/continuous-planning/'+encodeURIComponent(share.id),{expected_version:observedVersion,enabled:false,reason:reason.trim()}),'撤销请求已登记。'))done();
 }
 return <form className="scope-form form-stack" onSubmit={save}>
  <p>授权仅用于份额 {share.title} / {share.node_id||'未绑定'}，不会覆盖其他主机。</p>
  {changed&&<p className="hold">已观察的目标、基线、份额或需求授权版本变化，请关闭并重新核对。</p>}
  {!currentState.ready&&<p className="hold">需要已批准且准入的目标、确认的项目基线及原机绑定。已有授权仍可明确撤销。</p>}
  <fieldset><legend>明确允许的目标需求</legend>{currentState.requirements.map(r=><label key={r.id}><input type="checkbox" checked={requirements.includes(r.id)} onChange={e=>setRequirements(old=>e.target.checked?[...old,r.id]:old.filter(id=>id!==r.id))}/>{r.title} · 内容 v{Math.max(1,r.content_revision??1)}</label>)}
   {requirements.filter(id=>!(id in currentState.requirementRevisions)).map(id=><button type="button" key={id} onClick={()=>setRequirements(old=>old.filter(i=>i!==id))}>移除旧需求 {id}</button>)}
  </fieldset>
  <fieldset><legend>必须完成或验收的上游任务（仅依赖，不转移职责）</legend>{currentState.tasks.map(t=><label key={t.id}><input type="checkbox" checked={predecessors.includes(t.id)} onChange={e=>setPredecessors(old=>e.target.checked?[...old,t.id]:old.filter(id=>id!==t.id))}/>{t.title} · {snapshot.work_shares?.find(s=>s.id===t.work_share_id)?.title??'无份额'} · {t.state}</label>)}
   {predecessors.filter(id=>!(id in currentState.taskAuthorizations)).map(id=><button type="button" key={id} onClick={()=>setPredecessors(old=>old.filter(i=>i!==id))}>移除旧前置任务 {id}</button>)}
  </fieldset>
  <Field label="允许路径（每行一个）" hint="不得扩大项目和目标授权。仅选择属于原份额的路径，不使用任意通配符。"><textarea value={paths} onChange={e=>setPaths(e.target.value)} rows={3} required/></Field>
  <Field label="Owner 确认生效的后续规划规则" hint="明确写入允许的阶段或验收点；未采纳建议不会自动进入规则。"><textarea value={rules} onChange={e=>setRules(e.target.value)} rows={4} maxLength={16384} required/></Field>
  <Field label="批准或撤销原因"><textarea value={reason} onChange={e=>setReason(e.target.value)} rows={2} maxLength={4096} required/></Field>
  <div className="actions"><button className="primary" disabled={!valid||!rules.trim()||!reason.trim()||action.busy}>确认生效</button>{current?.enabled&&<button type="button" className="secondary" disabled={stale||current.version!==observedVersion||action.busy||!reason.trim()} onClick={()=>void revoke()}>撤销持续规划授权</button>}<button type="button" className="secondary" onClick={cancel}>取消</button></div><Feedback {...action}/>
 </form>;
}
