import { useEffect, useState } from 'react';
import type { ApiClient } from '../api/client';

type Fence = {card_id:string;card_version:number;task_id:string;task_version:number;candidate_id:string;candidate_version:number;authorization_version:number;source_run_id:string;original_node_id:string;head:string;base:string;mode:string};
type Receipt={id:string;fence:Fence;actor:string;confirmed_at:string};
type Status={state:string;reason:string;proposed?:Fence;confirmed?:Receipt;repair_reason?:string;repair_message?:string};

export function PRFixedCandidateLink({client,cardID,cardVersion}:{client:ApiClient;cardID:string;cardVersion:number}) {
 const [data,setData]=useState<Status>();
 const [current,setCurrent]=useState('');
 const [error,setError]=useState('');
 const [busy,setBusy]=useState(false);
 const [refresh,setRefresh]=useState(0);
 const path='/pr-inspection/'+encodeURIComponent(cardID)+'/fixed-link';
 useEffect(()=>{
  const controller=new AbortController();
  setData(undefined);setCurrent('');setError('');
  client.read<Status>(path,controller.signal).then(value=>{
   if(!controller.signal.aborted){setData(value);setCurrent(cardID+':'+cardVersion)}
  }).catch((e:unknown)=>{if(!controller.signal.aborted)setError(e instanceof Error?e.message:'无法核对固定候选')});
  return ()=>controller.abort();
 },[client,path,cardID,cardVersion,refresh]);
 const active=current===cardID+':'+cardVersion;
 const f=active?data?.proposed:undefined;
 async function confirm(){
  if(!f||busy)return;
  setBusy(true);setError('');
  try { await client.write<Receipt>(path,{expected:f});setRefresh(x=>x+1); }
  catch(e){setError(e instanceof Error?e.message:'关联确认失败');}
  finally{setBusy(false)}
 }
 return <section className="panel">
  <h4>固定候选关联（仅核对）</h4>
  {error&&<p role="alert">{error}</p>}
  {active&&data&&<p>{data.reason}</p>}
  {f&&<p>原任务 <code>{f.task_id}</code> · 原机 <code>{f.original_node_id}</code> · 固定候选 <code>{f.candidate_id}</code> · 授权版本 {f.authorization_version} · head <code>{f.head.slice(0,12)}</code> · base <code>{f.base.slice(0,12)}</code></p>}
  {active&&data?.confirmed&&<p className="muted">上次确认：{new Date(data.confirmed.confirmed_at).toLocaleString()}，候选 {data.confirmed.fence.candidate_id}。确认不是提审、返修、推送或合并授权。</p>}
  {f&&data?.state!=='linked'&&<button disabled={busy} onClick={()=>void confirm()}>确认此固定输入的只读关联</button>}
  {f&&data?.state==='linked'&&<>
   <p>请在原任务及候选页面继续使用既有审查与授权机制，不会在 PR 卡内自动执行。</p>
   {data.repair_message&&<p>{data.repair_message}</p>}
  </>}
  <button disabled={busy} onClick={()=>setRefresh(x=>x+1)}>重新核对</button>
 </section>;
}
