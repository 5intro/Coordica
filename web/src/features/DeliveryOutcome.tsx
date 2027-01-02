import { useState } from 'react';
import type { DeliveryResumePreview, Run, Snapshot, Task } from '../api.generated';
import { ApiClient } from '../api/client';
import { Feedback, Status, short } from '../components/ui';
import { useAction } from '../hooks/useAction';

// Compatibility with older generated clients: the server is the authority on
// evidence and whether a continuation is currently permitted.
export type Outcome = 'blocked' | 'partial' | 'delivered' | 'needs_verification';
export type DeliveryReport = {
  outcome: Outcome;
  last_successful_step?: string;
  remaining_items: string[] | null;
  diagnostic_code?: string;
  diagnosis?: string;
  continuation_conditions: string[] | null;
  process_exit_code?: number | null;
  process_state?: string;
  artifact_state?: string;
};
export type DeliveryStatus = {
  outcome: Outcome;
  source_run_id: string;
  original_node_id: string;
  artifact_id?: string;
  artifact_state: 'accepted' | 'not_accepted' | 'unknown';
  head?: string;
  base: string;
  original_base: string;
  frozen_main?: string;
  report?: DeliveryReport | null;
  holding: boolean;
  can_resume: boolean;
  can_verify?: boolean;
  reason: string;
  needs_owner_verification: boolean;
  continuation_state?: string;
  resume_authorized?: boolean;
};
export type ArtifactType='implementation'|'document';
export type DeliveryOutcomeSnapshot={delivery_outcome_supported?:boolean};
export type OutcomeTask = Task & { delivery_outcome?: DeliveryStatus | null; artifact_type?: string };
export type OutcomeRun = Run & { delivery_outcome?: DeliveryReport | null };
export function artifactTypeLabel(task:Task):string {
  if(task.verification) return '独立验证（无实现产物要求）';
  const actual=(task as OutcomeTask).artifact_type;
  if(actual==='document')return '纯文档交付';
  if(!actual || actual==='implementation')return actual ? '实现（含代码及配套文档）' : '实现（旧任务默认）';
  return '未识别的交付类型，需中心核对';
}
export function TaskArtifactType({task}:{task:Task}) {
  return <div><p>交付类型：{artifactTypeLabel(task)}</p>{!task.verification && task.state==='draft' && <small>交付类型是创建时的任务契约；当前草稿不可直接改写类型，确认无误再批准。若需更改，请另建正确类型的草稿并处理旧草稿。</small>}</div>;
}
export const outcomeLabels: Record<Outcome, string> = {
  blocked: '交付受阻', partial: '部分完成', delivered: '已交付 · 仍须核验业务验收', needs_verification: '证据待核验',
};
const validOutcome = (value: unknown): value is Outcome => typeof value === 'string' && Object.hasOwn(outcomeLabels, value);
export function deliveryStatus(task: Task): DeliveryStatus | undefined {
  const state = (task as OutcomeTask).delivery_outcome;
  return state && validOutcome(state.outcome) ? state : undefined;
}
export function deliveryReport(run: Run): DeliveryReport | undefined {
  const report = (run as OutcomeRun).delivery_outcome;
  return report && validOutcome(report.outcome) ? report : undefined;
}
export const technicalDeliveryHold = (task: Task) => ['delivery_blocked', 'delivery_partial', 'delivery_verification'].includes(task.hold_reason);
// An unresolved delivery may be fenced by a stronger pause. Never use the
// legacy generic resume to skip the exact-source continuation.
export const deliveryHold = (task: Task) => technicalDeliveryHold(task) || deliveryStatus(task)?.holding === true;
function continuationLabel(state:DeliveryStatus):string|undefined {
  if(state.continuation_state==='claimed')return '原机已领取续作 · 核对新执行';
  if(state.continuation_state==='waiting_stop_evidence')return '原机续作 · 等待停止和范围回执';
  if(state.resume_authorized===true&&state.continuation_state==='ready')return '原机续作已授权 · 等待原主机领取';
  return undefined;
}
export function deliveryLabel(task: Task) { const s=deliveryStatus(task); return s && (continuationLabel(s) || outcomeLabels[s.outcome]); }
export function runDeliveryLabel(run: Run) { const r=deliveryReport(run); return r && outcomeLabels[r.outcome]; }
export function RunDeliveryOutcome({ run, stale=false }: {run:Run;stale?:boolean}) {
  const report=deliveryReport(run);
  if (!report) return (run.kind==='implement' && run.quiescent && run.state==='succeeded') ? <small>旧执行未报告交付结果；不能由进程结束推定产物或业务完成。</small> : null;
  return <div aria-label="本次运行交付结果">
    <small>{stale ? '上次记录 · ' : ''}交付报告：{outcomeLabels[report.outcome]}。独立于进程结束状态，不等于中心接收产物或业务验收。</small>
    {Number.isInteger(report.process_exit_code) && <small>报告进程退出码：{report.process_exit_code}（不是交付验收）</small>}
    <ReportFacts report={report}/>
  </div>;
}
const remainingLabels:Record<string,string>={implementation:'完成尚未交付的实现',tests:'执行并核对测试',documentation:'补齐任务约定的文档',acceptance:'按需求验收标准核对结果',environment:'恢复执行环境',dependency:'解决任务依赖',owner_decision:'获取必要的 Owner 决策'};
function ReportFacts({report}:{report?:DeliveryReport|null}) {
  if (!report) return <small>未收到完整交付证据。</small>;
  return <dl className="facts">
    <dt>最后成功步骤</dt><dd>{report.last_successful_step || '尚未记录'}</dd>
    <dt>剩余事项</dt><dd>{report.remaining_items?.length ? <ul>{report.remaining_items.map((item,index)=><li key={index}>{remainingLabels[item]??item}</li>)}</ul> : '未提供剩余事项证据'}</dd>
    {report.diagnosis && <><dt>诊断</dt><dd>{report.diagnosis}</dd></>}
    <dt>接续条件</dt><dd>{report.continuation_conditions?.length ? <ul>{report.continuation_conditions.map((item,index)=><li key={index}>{item}</li>)}</ul> : '由中心重新核验'}</dd>
  </dl>;
}

type DetailProps = {task:Task; state:DeliveryStatus; run?:Run; host?:string; stale?:boolean; artifactAccepted?:boolean};
export function DeliveryFacts({task,state,run,host,stale,artifactAccepted=false}:DetailProps) {
  const artifact = state.artifact_state === 'accepted' || (!state.artifact_state && artifactAccepted) ? '中心已接收固定产物（不等于验收）' : state.artifact_state === 'not_accepted' ? '尚未接收固定产物' : '产物接收状态待核对';
  const process = run?.id === state.source_run_id ? run : undefined;
  return <section className="detail-section" aria-label="任务交付结果">
    <h3>交付结果 <Status value={state.outcome === 'blocked' ? 'blocked' : state.outcome === 'partial' ? 'paused' : 'neutral'} label={outcomeLabels[state.outcome]}/></h3>
    {stale && <p className="hold">上次记录 · 当前状态待核对，不能据此授权继续。</p>}
    <dl className="facts">
      <dt>进程执行</dt><dd>{process ? <><Status value={process.state}/>{Number.isInteger(state.report?.process_exit_code) && ` · 报告退出码 ${state.report?.process_exit_code}`}{process.quiescent ? ' · 已确认静止' : ' · 未确认静止'}</> : '缺少可核对的来源运行'}</dd>
      <dt>产物接收</dt><dd>{artifact}{state.artifact_id ? <> · <code>{short(state.artifact_id)}</code></> : null}</dd>
      <dt>业务结果</dt><dd>{task.state==='integrated' || task.state==='verified' ? '任务工作流已完成；不据进程退出或自述推定业务验收' : '尚不能认定需求验收或允许合并'}</dd>
      <dt>原执行主机</dt><dd>{host || state.original_node_id || '尚未核对'}</dd>
      <dt>来源运行</dt><dd><code>{state.source_run_id || '尚未核对'}</code></dd>
      {state.frozen_main && <><dt>冻结主干</dt><dd><code title={state.frozen_main}>{short(state.frozen_main)}</code></dd></>}
      {state.base && <><dt>本次工作输入</dt><dd><code title={state.base}>{short(state.base)}</code></dd></>}
      {state.head && <><dt>原工作成果</dt><dd><code title={state.head}>{short(state.head)}</code></dd></>}
    </dl>
    <ReportFacts report={state.report}/>
    {continuationLabel(state) && <p role="status">{continuationLabel(state)}</p>}
    {state.reason && <p className={state.holding?'hold':'muted'}>{state.holding?'当前接续条件：':'当前核验状态：'}{state.reason}</p>}
    <p className="muted">{state.needs_owner_verification ? '需要 Owner 核验材料；核验不等于自动补充授权或批准合并。' : '技术交付状态在原任务查看。仅在确需人决定时进入决策池。'}</p>
  </section>;
}

export function TaskDeliveryOutcome({task,snapshot,client,refresh,stale=false,remoteUnknown=false}: {task:Task;snapshot:Snapshot;client:ApiClient;refresh:()=>void;stale?:boolean;remoteUnknown?:boolean}) {
  const state=deliveryStatus(task);
  const action=useAction(refresh);
  const [reason,setReason]=useState('');
  const [submitted,setSubmitted]=useState('');
  const [previewed,setPreviewed]=useState('');
  const [suiteId,setSuiteId]=useState('');
  const [testSeconds,setTestSeconds]=useState(300);
  if (!state) return null;
  const run=snapshot.runs?.find(r=>r.id===state.source_run_id && r.task_id===task.id && r.node_id===state.original_node_id);
  const node=snapshot.nodes?.find(n=>n.id===state.original_node_id);
  const candidate=snapshot.candidates?.find(c=>c.task_id===task.id&&c.source_run_id===state.source_run_id&&c.head===state.head);
  const host=node?.name || state.original_node_id;
  const key=JSON.stringify([task.id,task.version,state.source_run_id,state.head,state.frozen_main]);
  const requiresPreview=Boolean(state.frozen_main);
  const canResume=state.holding===true && !state.resume_authorized && !['claimed','waiting_stop_evidence'].includes(state.continuation_state??'') && state.can_resume===true && !stale && !remoteUnknown && snapshot.project?.paused===false && !task.current_run_id && Boolean(run?.quiescent && state.source_run_id && state.original_node_id && state.head) && !node?.revoked && submitted!==key && !['integrated','verified','cancelled'].includes(task.state);
  const suites=(snapshot.test_suites??[]).filter(s=>s.enabled);
  const selectedSuite=suites.find(s=>s.id===suiteId);
  const linked=(snapshot.tasks??[]).filter(t=>t.verification?.held_delivery?.task_id===task.id && t.verification.held_delivery.source_run_id===state.source_run_id && t.verification.commit===state.head);
  const canVerify=state.can_verify===true&&state.holding&&state.artifact_state==='accepted'&&!stale&&!remoteUnknown&&snapshot.project?.paused===false;
  return <>
    <DeliveryFacts task={task} state={state} run={run} host={host} stale={stale} artifactAccepted={Boolean(candidate)}/>
    <section className="detail-section"><h3>固定成果证据</h3>
      <p>{candidate?.commit ? <>已建立候选：<code title={candidate.commit}>{short(candidate.commit)}</code> · {candidate.state}</> : '尚未建立可核验的候选提交。'}</p>
      <p>{candidate?.review ? <>独立审查：{candidate.review.verdict}</> : '尚未收到该成果的独立审查。'}</p>
      {linked.map(v=><div key={v.id}><a href={`#testing?task=${encodeURIComponent(v.id)}`}>{v.title}</a> · {v.state}{v.hold_reason&&` · ${v.hold_reason}`}
        {(snapshot.runs??[]).filter(r=>r.task_id===v.id&&r.kind==='verification').map(r=><p key={r.id}><a href={`#testing?run=${encodeURIComponent(r.id)}`}>执行记录 {short(r.id)}</a> · {r.state} · {r.test_report?.checks?.filter(c=>c.passed).length??0}/{r.test_report?.checks?.length??0} 项通过</p>)}
      </div>)}
      {canVerify&&<div><p>只在中心的独立工作区运行已配置的测试套件，不重新开发、不自动放行候选。</p>
        <label className="field"><span>验证套件</span><select value={suiteId} onChange={e=>setSuiteId(e.target.value)}><option value="">选择套件</option>{suites.map(s=><option key={s.id} value={s.id}>{s.name} · v{s.version}</option>)}</select></label>
        <label className="field"><span>本次验证时限（秒）</span><input type="number" min={1} max={3600} value={testSeconds} onChange={e=>setTestSeconds(Number(e.target.value))}/></label>
        <button type="button" className="secondary" disabled={!selectedSuite||!Number.isInteger(testSeconds)||testSeconds<1||testSeconds>3600||action.busy} onClick={async()=>{
          if(!selectedSuite||!window.confirm('只授权本次有限时长独立验证；原任务和代码继续保留，不授予合并或重新开发权限。'))return;
          await action.execute(()=>client.write<Task>(`/tasks/${encodeURIComponent(task.id)}/delivery-verify`,{expected_version:task.version,source_run_id:state.source_run_id,expected_head:state.head,suite_id:selectedSuite.id,suite_version:selectedSuite.version,budget_seconds:testSeconds,max_run_seconds:testSeconds}),'已请求同一固定快照的独立验证；结果在测试中心查看。');
        }}>单独验证固定快照</button><Feedback {...action}/>
      </div>}
    </section>
    {state.holding===true && !state.resume_authorized && !['claimed','waiting_stop_evidence'].includes(state.continuation_state??'') && <div className="detail-section">
      <h3>原机续作</h3>
      <p>保留原主机与成果，不重新分派，不增加修复额度，也不自动解除项目暂停。继续前中心核验来源、当前版本与授权。</p>
      {snapshot.project?.paused && <p className="hold">项目已暂停；续作不能自动恢复调度。</p>}
      {requiresPreview && <div>
        <p>{previewed===key?'中心已核验冻结主干、原工作输入、成果和授权；确认时会重新核验。':'当前只核验了本地记录，尚需核对远端主干和固定快照。'}</p>
        <button type="button" className="secondary" disabled={!canResume||action.busy} onClick={async()=>{
          setPreviewed('');
          const ok=await action.execute(async()=>{
            const p=await client.write<DeliveryResumePreview>(`/tasks/${encodeURIComponent(task.id)}/delivery-resume-preview`,{expected_version:task.version,source_run_id:state.source_run_id,expected_head:state.head??'',reason:''});
            if(p.task_version!==task.version||p.source_run_id!==state.source_run_id||p.original_node_id!==state.original_node_id||p.work_input!==state.base||p.frozen_main!==state.frozen_main||p.head!==state.head)throw new Error('核验结果与本次快照不一致，请刷新后重新核验。');
          },'快照核验通过，未授权执行。');
          if(ok)setPreviewed(key);
        }}>核验原快照</button>
      </div>}
      <label className="field"><span>Owner 接续说明</span><textarea value={reason} onChange={e=>setReason(e.target.value)} disabled={!canResume||action.busy} maxLength={1000}/></label>
      <button type="button" className="secondary" disabled={!canResume||action.busy||!reason.trim()||(requiresPreview&&previewed!==key)} onClick={async()=>{
        if(!canResume||!reason.trim()||(requiresPreview&&previewed!==key)||!window.confirm('确认仅在原主机从当前已留存的成果继续？不扩大授权、不消耗代码返修额度，不恢复暂停项目。'))return;
        const ok=await action.execute(()=>client.write<Task>(`/tasks/${encodeURIComponent(task.id)}/delivery-resume`,{expected_version:task.version,source_run_id:state.source_run_id,expected_head:state.head ?? '',reason:reason.trim()}),'已提交原机续作指令，实际执行与回执以中心记录为准。');
        if(ok)setSubmitted(key);else if(requiresPreview)setPreviewed('');
      }}>原机接续交付</button>{!canVerify&&<Feedback {...action}/>}
    </div>}
  </>;
}
