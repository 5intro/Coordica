import {useEffect,useState} from 'react';
import type {ApiClient} from '../api/client';

type Record = {card_id:string;node_id:string;source:string;received_at:string;viewer_current?:boolean;viewer_author_relation?:string;receipt:{grant:{card_id:string;node_id:string;head:string;base:string};observation?:{viewer_account_id?:number}}};
type History={records:Record[]};
const positive=(v:unknown):v is number=>typeof v==='number'&&Number.isSafeInteger(v)&&v>0;
const viewer=(r:Record)=>r.receipt?.observation?.viewer_account_id;
const valid=(r:Record,id:string)=>r?.card_id===id&&r.source==='runner_advisory'&&!!r.node_id&&r.receipt?.grant?.node_id===r.node_id&&r.receipt.grant.card_id===id&&Number.isFinite(Date.parse(r.received_at));
export function PRViewerAdvisory({client,cardID,version,head,base}:{client:ApiClient;cardID:string;version:number;head:string;base:string}){
 const [records,setRecords]=useState<Record[]>([]);
 const [loaded,setLoaded]=useState(false);
 useEffect(()=>{
  const controller=new AbortController();let live=true,pending=false;
  const read=async()=>{
   if(pending)return;pending=true;
   try{
    const got=await client.read<History>('/pr-inspection/'+encodeURIComponent(cardID)+'/node-observations',controller.signal);
    if(!live)return;
    if(!got||!Array.isArray(got.records)||got.records.length>20||!got.records.every(r=>valid(r,cardID)))throw new Error('scope');
    setRecords(got.records);setLoaded(true);
   }catch{if(live&&!controller.signal.aborted){setRecords([]);setLoaded(false);}}
   finally{pending=false;}
  };
  setRecords([]);setLoaded(false);void read();const timer=window.setInterval(read,5000);
  return()=>{live=false;controller.abort();window.clearInterval(timer);};
 },[client,cardID,version,head,base]);
 const scoped=records.filter(r=>valid(r,cardID));
 const current=scoped.filter(r=>r.viewer_current===true&&r.receipt.grant.head===head&&r.receipt.grant.base===base&&positive(viewer(r)));
 const shared=new Map<number,Set<string>>();
 for(const r of scoped){const id=viewer(r);if(positive(id)){const set=shared.get(id)??new Set<string>();set.add(r.node_id);shared.set(id,set);}}
 return <section aria-label="巡检账号观察" className="panel">
  <h4>巡检账号观察（仅提示）</h4>
  <p>节点以本机配置的 GitHub 巡检凭据获取账号 ID。相同账号提示自检风险；不同账号不能证明独立审查，也不能替代正式批准。</p>
  {!current.length&&<p>{loaded?'当前账号未知或观察已过期':'账号观察暂不可用；不能推断独立性'}</p>}
  {current.map(r=><p key={r.node_id}>当前主责节点 {r.node_id} · GitHub ID {viewer(r)} · {r.viewer_author_relation==='same_account'?'与 PR 作者为同一账号（自检风险）':r.viewer_author_relation==='different_observed_accounts'?'观察到不同账号，不代表独立审查':'作者身份未知'} · 最近接收 {new Date(r.received_at).toLocaleString()}</p>)}
  {[...shared].filter(([,nodes])=>nodes.size>1).map(([id,nodes])=><p key={id}>本页历史观察中 {nodes.size} 台节点使用同一 GitHub ID {id}；不是当前凭据或执行身份的证明。</p>)}
 </section>;
}
