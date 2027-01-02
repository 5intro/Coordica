import { useEffect, useState } from 'react';
import type { ApiClient } from '../api/client';
type Issue={id:string;version:number;thread_id:number;path?:string;line?:number;state:string;comment_count:number;source_url:string;first_head:string;last_head:string;last_base:string;reservation_preview?:string};
type Event={issue_id:string;issue_version:number;head:string;base:string;at:string;kind:string;comment_count:number};
type Provider={provider:string;kind:string;state:string;url?:string;head_proof_verified:boolean;base_proof_verified:boolean};
type Audit={card_id:string;card_version:number;head:string;base:string;current_observation:boolean;next_step:string;review_policy_met:boolean;formal_approvals_verified:number;approval_events_observed:number;provider_reports:Provider[];fixed_candidate_id?:string;local_receipt_state:string;local_review_node_id?:string;issues:Issue[];issue_next?:number;events:Event[];event_next?:number;unlinked_inline_comments:number;human_request_available:boolean;human_request?:{state:string;at:string;reason:string}};
const steps:Record<string,string>={
 project_paused:'项目暂停；按原流程核对后恢复。',
 pr_not_open:'PR 非开启状态，保留历史。',
 draft_tracking_only:'草稿仅跟踪，不排审查。',
 refresh_observation:'当前比较证据待核实，先刷新巡检。',
 confirm_attribution:'确认原任务与主责节点归属。',
 recheck_task_binding:'归属与当前任务不一致，需复核原绑定。',
 await_task_binding:'尚无任务归属，记录不授予执行权限。',
 await_fixed_pr_input:'等待原任务固定 PR 输入与停止证据，不从主干重做。',
 verify_provider_review_base:'已取得可信 Head 证据；仍需核验审查覆盖的 Base。',
 verify_independent_reviewer:'已有原候选审查回执；尚无独立身份的充分证明。',
 request_internal_human_review:'可记录内部人工审查请求；尚未派发。',
 internal_human_request_recorded:'内部人工审查请求已记录；未发送或派发。',
};
const receiptLabels:Record<string,string>={
 no_fixed_pr_input:'尚无已验证的固定候选', task_binding_changed:'任务归属已变化',
 current_candidate_review_required:'当前固定候选待复核',
 current_receipt_identity_unverified:'已核对当前候选审查回执；独立身份未核验',
 same_node_self_check:'同机回执，仅计自检', review_receipt_unverified:'审查回执待核对',
};
const oid=(s:string)=>s.slice(0,12);
const time=(s:string)=>new Date(s).toLocaleString();
function sourceLink(url:string|undefined,label:string){
 try{if(url){const u=new URL(url);if(u.protocol==='https:'&&u.hostname==='github.com'&&!u.username&&!u.password)return <a href={u.href} target="_blank" rel="noreferrer">{label}</a>;}}catch{/* No link for unverified URL. */}
 return <span>{label}</span>;
}
export function PRReviewAuditPane({client,cardID,version,observedAt}:{client:ApiClient;cardID:string;version:number;observedAt?:string}){
 const [audit,setAudit]=useState<Audit>();const [error,setError]=useState('');const [reason,setReason]=useState('');const [busy,setBusy]=useState(false);
 const path='/pr-inspection/'+encodeURIComponent(cardID);
 const readAudit=async()=>{
  const value=await client.read<Audit>(path+'/review-audit');if(!value||value.card_id!==cardID||!Array.isArray(value.issues))throw new Error('审查判定尚不可用');
  setAudit(value);setError('');
 };
 useEffect(()=>{
  setReason('');let live=true;const controller=new AbortController();
  client.read<Audit>(path+'/review-audit',controller.signal).then(value=>{if(live&&value?.card_id===cardID&&Array.isArray(value.issues)){setAudit(value);setError('');}else if(live)setError('旧版尚无审查判定接口');}).catch(()=>{if(live&&!controller.signal.aborted)setError('审查证据读取失败，不能推断通过');});
  return()=>{live=false;controller.abort();};
 },[client,path,cardID,version,observedAt]);
 async function request(){
  if(!audit||audit.card_id!==cardID||audit.card_version!==version)return;setBusy(true);
  try{await client.write(path+'/human-review-request',{expected_version:version,head:audit.head,base:audit.base,reason});await readAudit();setReason('');}
  catch(e){setError(e instanceof Error?e.message:'内部请求未确认');}finally{setBusy(false);}
 }
 async function page(kind:'issue'|'event'){
  const cursor=kind==='issue'?audit?.issue_next:audit?.event_next;if(!cursor||!audit)return;
  try{const got=await client.read<Audit>(path+'/review-audit?'+kind+'_before='+cursor);
   if(got.card_id!==cardID||got.card_version!==audit.card_version||got.head!==audit.head||got.base!==audit.base){await readAudit();return;}
   setAudit(old=>old?.card_id===cardID?kind==='issue'?{...old,issues:[...old.issues,...got.issues],issue_next:got.issue_next}:{...old,events:[...old.events,...got.events],event_next:got.event_next}:old);
  }catch{setError('审查历史读取失败');}
 }
 return <section className="panel" aria-label="PR 审查判定">
  <h4>固定审查比较与下一步（只读判定）</h4>
  <p className="muted">外部评论、CI、内部回执和正式批准分开核验。此页面不授予返修或合并权限。</p>
  {error&&<p role="status">{error}</p>}
  {audit?.card_id===cardID&&<>
   <p>Head <code>{oid(audit.head)}</code> · Base <code>{oid(audit.base)}</code> · {audit.current_observation&&audit.card_version===version&&!error?'当前只读观察已采集':'当前证据待更新'} · {audit.review_policy_met&&audit.card_version===version&&!error?'局部审查政策满足（非合并授权）':'审查政策待核验'}</p>
   <p>{steps[audit.next_step]??'需核对审查证据。'}</p>
   <p>当前 Head 的批准事件：{audit.approval_events_observed}；已验证当前比较、权限的正式批准：{audit.formal_approvals_verified}。</p>
   <p>GitHub API 评审事件尚不能单独证明审查 Base 和审查人当前权限；普通评论不算批准。</p>
   <p>{receiptLabels[audit.local_receipt_state]??'本地审查回执待核验'}{audit.local_review_node_id&&' · 节点 '+audit.local_review_node_id}{audit.fixed_candidate_id&&' · 原候选 '+audit.fixed_candidate_id}</p>
   {audit.provider_reports.map(report=><p key={report.provider+'/'+report.kind}>{sourceLink(report.url,report.provider+' / '+report.kind)} · {report.head_proof_verified?'可信 Head 证据：'+report.state:'可信来源待核验'} · {report.base_proof_verified?'当前 Base 已证实':'审查 Base 未证实'}</p>)}
   {audit.human_request&&<p role="status">人工审查请求已记录（未外发、未派发） · {time(audit.human_request.at)}</p>}
   {audit.human_request_available&&audit.card_version===version&&!error&&<div>
    <label>内部人工审查请求原因 <input maxLength={1000} value={reason} onChange={e=>setReason(e.target.value)}/></label>
    <button disabled={busy||!reason.trim()} onClick={()=>void request()}>记录人工审查请求（不发送 GitHub）</button>
   </div>}
   <h4>行内问题索引（元数据待核，不是代码缺陷结论）</h4>
   {audit.unlinked_inline_comments>0&&<p>{audit.unlinked_inline_comments} 条评论的线程归属无法确认；未新建问题。</p>}
   {audit.issues.map(issue=><details key={issue.id}><summary>{sourceLink(issue.source_url,'线程 #'+issue.thread_id)} · {issue.path??'路径待核'}:{issue.line??'未知'} · {issue.state==='metadata_observed_current_round'?'当前轮已观察元数据':'待逐项复核'} · {issue.comment_count} 条</summary>
    <p>首次 Head {oid(issue.first_head)} · 最近 Head/Base {oid(issue.last_head)} / {oid(issue.last_base)} · 版本 {issue.version}</p>
    <p>真实缺陷与解决状态未核验，不自动创建返修。{issue.reservation_preview&&'去重身份预览：'+issue.reservation_preview.slice(0,22)+'…（未占用）'}</p>
   </details>)}
   {!audit.issues.length&&<p>尚无可确认稳定线程身份的元数据；不代表无问题。</p>}
   {audit.issue_next&&<button onClick={()=>void page('issue')}>载入更多线程索引</button>}
   <details><summary>线程观察变更历史</summary>{audit.events.map(event=><p key={event.issue_id+'/'+event.issue_version}>{event.kind==='first_observed'?'首次观察':'元数据变化'} · {time(event.at)} · {oid(event.head)} / {oid(event.base)} · 版本 {event.issue_version} · {event.comment_count} 条</p>)}
    {audit.event_next&&<button onClick={()=>void page('event')}>载入更早观察历史</button>}
   </details>
  </>}
 </section>;
}
