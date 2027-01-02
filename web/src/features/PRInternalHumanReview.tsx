import { useEffect, useRef, useState } from 'react';
import type { ApiClient } from '../api/client';

type Props = {client:ApiClient;projectID:string;repositoryID:number;policyVersion:number;configVersion:number;cardID:string;cardVersion:number;head:string;base:string;observedAt?:string;enabled:boolean};
type Kind = 'comment'|'approve'|'changes_requested'|'blocked';
type Event = {id:string;card_id:string;card_version:number;project_id:string;repository_id:number;number:number;policy_version:number;config_version:number;head:string;base:string;version:number;previous_version:number;actor:string;kind:Kind;note:string;created_at:string;source:string};
type Status = {card_id:string;card_version:number;version:number;project_id:string;repository_id:number;policy_version:number;config_version:number;head:string;base:string;record_available:boolean;current_decision?:Event;previous_decision?:Event;events:Event[];next?:number;formal_github_approval:boolean;independent_execution_verified:boolean;state:string};
const labels:Record<Kind,string>={comment:'评论',approve:'内部认可（非合并批准）',changes_requested:'内部建议修改',blocked:'内部阻断意见'};
const whole=(n:unknown,min:number)=>typeof n==='number'&&Number.isSafeInteger(n)&&n>=min;
const oid=(s:string)=>typeof s==='string'&&/^(?:[a-f0-9]{40}|[a-f0-9]{64})$/.test(s);
const stamp=(s:string)=>Number.isFinite(Date.parse(s))?new Date(s).toLocaleString():'未知';
const validEvent=(v:Event,p:Props)=>!!v&&typeof v.id==='string'&&/^prhumanreview_[a-f0-9]{64}$/.test(v.id)&&v.card_id===p.cardID&&v.project_id===p.projectID&&v.repository_id===p.repositoryID&&whole(v.version,1)&&v.previous_version===v.version-1&&whole(v.card_version,1)&&whole(v.policy_version,0)&&whole(v.config_version,1)&&whole(v.number,1)&&oid(v.head)&&oid(v.base)&&v.head!==v.base&&typeof v.actor==='string'&&!!v.actor&&Object.hasOwn(labels,v.kind)&&typeof v.note==='string'&&Number.isFinite(Date.parse(v.created_at))&&v.source==='internal_owner_opinion';
const exactEvent=(v:Event,p:Props)=>validEvent(v,p)&&v.card_version===p.cardVersion&&v.policy_version===p.policyVersion&&v.config_version===p.configVersion&&v.head===p.head&&v.base===p.base;
function validScope(p:Props){return !!p.projectID&&!!p.cardID&&whole(p.repositoryID,1)&&whole(p.policyVersion,0)&&whole(p.configVersion,1)&&whole(p.cardVersion,1)&&oid(p.head)&&oid(p.base)&&p.head!==p.base;}
function validStatus(s:Status,p:Props){
 if(!s||s.card_id!==p.cardID||s.card_version!==p.cardVersion||s.project_id!==p.projectID||s.repository_id!==p.repositoryID||s.policy_version!==p.policyVersion||s.config_version!==p.configVersion||s.head!==p.head||s.base!==p.base||!whole(s.version,0)||typeof s.record_available!=='boolean'||s.formal_github_approval!==false||s.independent_execution_verified!==false||typeof s.state!=='string'||!Array.isArray(s.events)||s.events.length>20||s.next!==undefined&&!whole(s.next,1))return false;
 if(s.current_decision&&(!s.record_available||!exactEvent(s.current_decision,p)||s.current_decision.kind==='comment'||s.current_decision.version>s.version))return false;
 if(s.previous_decision&&(!validEvent(s.previous_decision,p)||s.previous_decision.kind==='comment'||s.previous_decision.version>s.version))return false;
 return s.events.every(e=>validEvent(e,p)&&e.version<=s.version)&&new Set(s.events.map(e=>e.id)).size===s.events.length;
}
export function PRInternalHumanReview(p:Props){
 const key=JSON.stringify([p.projectID,p.repositoryID,p.policyVersion,p.configVersion,p.cardID,p.cardVersion,p.head,p.base,p.enabled]);
 return <ReviewSession key={key} {...p}/>;
}
function ReviewSession(p:Props){
 const path='/pr-inspection/'+encodeURIComponent(p.cardID)+'/internal-human-review';
 const [status,setStatus]=useState<Status>(),[older,setOlder]=useState<Event[]>([]),[cursor,setCursor]=useState<number>(),[error,setError]=useState(''),[message,setMessage]=useState(''),[readOK,setReadOK]=useState(false),[busy,setBusy]=useState(false),[moreBusy,setMoreBusy]=useState(false),[refresh,setRefresh]=useState(0),[kind,setKind]=useState<Kind>('comment'),[note,setNote]=useState(''),[ack,setAck]=useState('');
 const writing=useRef(false),readingMore=useRef(false),epoch=useRef(0),lastVersion=useRef<number|undefined>(undefined);
 useEffect(()=>{
  const controller=new AbortController();let live=true,pending=false;
  async function read(){
   if(pending||writing.current||readingMore.current||!validScope(p))return;pending=true;const readEpoch=epoch.current;
   try{const got=await p.client.read<Status>(path,controller.signal);if(!live||writing.current||epoch.current!==readEpoch)return;if(!validStatus(got,p))throw new Error('scope');if(lastVersion.current!==got.version){lastVersion.current=got.version;setOlder([]);setCursor(got.next);setAck('');}setStatus(got);setReadOK(true);setError('');}
   catch{if(live&&!controller.signal.aborted&&!writing.current&&epoch.current===readEpoch){setReadOK(false);setAck('');setError('内部审查记录无法核对或旧版不支持。保留上次记录，刷新后再提交。');}}
   finally{pending=false;}
  }
  void read();const timer=window.setInterval(read,5000);return()=>{live=false;controller.abort();window.clearInterval(timer);};
 },[p.client,path,p.projectID,p.repositoryID,p.policyVersion,p.configVersion,p.cardVersion,p.head,p.base,p.observedAt,refresh]);
 const ready=p.enabled&&validScope(p)&&readOK&&!!status&&validStatus(status,p)&&status.record_available;
 const ackKey=JSON.stringify([p.cardID,p.cardVersion,p.head,p.base,p.projectID,p.repositoryID,p.policyVersion,p.configVersion,status?.version,kind,note]);
 async function record(){
  if(!ready||!status||writing.current||ack!==ackKey||!note.trim()||note.length>1000)return;
  const body={expected_card_version:p.cardVersion,expected_version:status.version,project_id:p.projectID,repository_id:p.repositoryID,policy_version:p.policyVersion,config_version:p.configVersion,head:p.head,base:p.base,kind,note:note.trim()};
  writing.current=true;epoch.current++;setBusy(true);setError('');setMessage('');
  try{const valid=(r:Event)=>exactEvent(r,p)&&r.kind===kind&&(r.version===body.expected_version+1&&r.previous_version===body.expected_version||r.version===body.expected_version&&status.events.some(e=>e.id===r.id&&e.note===r.note&&e.kind===r.kind&&e.version===r.version));
   const rec=await p.client.write<Event>(path,body,undefined,{},valid,p.projectID);if(!valid(rec))throw new Error('receipt');
   setNote('');setAck('');setMessage('已保存内部人工意见；未创建任务或发布 GitHub 审查。');setReadOK(false);setRefresh(v=>v+1);
  }catch{setReadOK(false);setAck('');setError('未确认提交结果。保留说明，重新核对记录后再决定；不会自动派发、返修或合并。');}
  finally{writing.current=false;setBusy(false);}
 }
 async function more(){
  if(!cursor||!status||readingMore.current||writing.current)return;
  const expectedVersion=status.version;readingMore.current=true;setMoreBusy(true);epoch.current++;
  try{const got=await p.client.read<Status>(path+'?before='+cursor);if(!validStatus(got,p)||got.version!==expectedVersion)throw new Error('history changed');setOlder(old=>[...old,...got.events].filter((v,i,a)=>a.findIndex(e=>e.id===v.id)===i));setCursor(got.next);}
  catch{setReadOK(false);setAck('');setError('历史读取结果无法核对。请刷新当前记录。');}
  finally{readingMore.current=false;setMoreBusy(false);}
 }
 function renderEvent(e:Event){return <div key={e.id} className="panel"><p><strong>{labels[e.kind]}</strong> · 内部意见版本 {e.version} · {stamp(e.created_at)} · {e.actor}</p><p>{e.note}</p><p>Head <code>{e.head}</code><br/>Base <code>{e.base}</code><br/>卡片版本 {e.card_version} · 策略版本 {e.policy_version} · 巡检配置版本 {e.config_version}</p></div>;}
 const events=[...(status?.events??[]),...older].filter((v,i,a)=>a.findIndex(e=>e.id===v.id)===i);
 return <section className="panel" aria-label="Owner 内部人工审查">
  <h4>内部人工审查记录</h4>
  <p>这里保存 Owner 对固定比较的意见，不是 GitHub APPROVED、独立审查通过或合并授权；不会触发开发、返修、推送或合并。</p>
  <p>Head <code>{p.head}</code><br/>Base <code>{p.base}</code><br/>卡片版本 {p.cardVersion} · 内部意见版本 {status?.version??'待核对'} · 策略版本 {p.policyVersion} · 巡检配置版本 {p.configVersion}</p>
  <button disabled={busy||moreBusy} onClick={()=>{setReadOK(false);setAck('');setOlder([]);setCursor(undefined);setStatus(undefined);lastVersion.current=undefined;setRefresh(v=>v+1);}}>重新核对内部意见</button>
  {error&&<p role="alert">{error}</p>}{message&&<p role="status">{message}</p>}
  {status?.current_decision&&<><h5>{ready?'当前已记录的内部意见':'上次记录的意见（尚未重新核对）'}</h5>{renderEvent(status.current_decision)}</>}
  {status?.previous_decision&&<><h5>之前的意见（当前比较已失效或证据不可用）</h5>{renderEvent(status.previous_decision)}</>}
  {!status?.current_decision&&!status?.previous_decision&&<p>暂无已记录的内部决定。</p>}
  {!ready&&<p>当前比较未准备好或记录无法核对，只能查看已有历史。</p>}
  <label>内部意见类型 <select value={kind} disabled={!ready||busy} onChange={e=>{setKind(e.target.value as Kind);setAck('');}}>{Object.entries(labels).map(([k,v])=><option key={k} value={k}>{v}</option>)}</select></label>
  <label>内部审查说明 <textarea value={note} maxLength={1000} disabled={!ready||busy} onChange={e=>{setNote(e.target.value);setAck('');}}/></label>
  <label><input type="checkbox" disabled={!ready||busy||!note.trim()} checked={ack===ackKey} onChange={e=>setAck(e.target.checked?ackKey:'')}/> 我已核对固定 Head/Base 与记录版本，确认仅保存内部意见</label>
  <button disabled={!ready||busy||ack!==ackKey||!note.trim()} onClick={()=>void record()}>{busy?'保存中…':'保存内部意见'}</button>
  <details><summary>不可改写的意见历史（{events.length} 条已读取）</summary>{events.map(renderEvent)}{cursor&&<button disabled={moreBusy||busy} onClick={()=>void more()}>{moreBusy?'读取中…':'载入更早意见'}</button>}</details>
 </section>;
}
