import { useEffect, useRef, useState } from 'react';
import type { ApiClient } from '../api/client';

type ProjectScope = { projectID:string; projectVersion:number; policyVersion:number; configVersion:number; repositoryID:number };
type MaterialProps = ProjectScope & { client:ApiClient; cardID:string; cardVersion:number; head:string; base:string; files:string[]; enabled:boolean };
type MaterialEntry = { path:string; status?:string; failure?:string; source_oid?:string; source_sha256?:string; source_bytes?:number; diff_sha256?:string; diff_bytes?:number };
type Manifest = { id:string; project_id:string; project_version:number; policy_version:number; config_version:number; repository_id:number; card_id:string; card_version:number; head:string; base:string; complete:boolean; entries:MaterialEntry[] };
const positive = (v:unknown):v is number => typeof v==='number'&&Number.isSafeInteger(v)&&v>0;
const nonnegative = (v:unknown):v is number => typeof v==='number'&&Number.isSafeInteger(v)&&v>=0;
const stamp = (s:string|undefined) => s&&Number.isFinite(Date.parse(s))?new Date(s).toLocaleString():'未知';
const oid = (s:string) => /^(?:[0-9a-f]{40}|[0-9a-f]{64})$/.test(s);
const digest = (s:unknown) => typeof s==='string'&&/^[0-9a-f]{64}$/.test(s);
function validPath(path:string){
 return typeof path==='string'&&path.length>0&&path.length<=1024&&!/[\\:\r\n\t\x00*?\[\]]/.test(path)&&!path.startsWith('/')&&path.split('/').every(p=>p!==''&&p!=='.'&&p!=='..');
}
function validScope(p:ProjectScope){
 return !!p.projectID&&positive(p.repositoryID)&&nonnegative(p.policyVersion)&&positive(p.configVersion)&&positive(p.projectVersion);
}
function exactPaths(files:string[]){
 return Array.isArray(files)&&files.length>0&&files.length<=16&&files.every(validPath)&&new Set(files).size===files.length;
}
function validManifest(m:Manifest,p:MaterialProps){
 if(!m||typeof m.id!=='string'||!/^pr_material_[0-9a-f]{64}$/.test(m.id)||m.project_id!==p.projectID||m.project_version!==p.projectVersion||m.policy_version!==p.policyVersion||m.config_version!==p.configVersion||m.repository_id!==p.repositoryID||m.card_id!==p.cardID||m.card_version!==p.cardVersion||m.head!==p.head||m.base!==p.base||typeof m.complete!=='boolean'||!Array.isArray(m.entries))return false;
 const paths=m.entries.map(e=>e?.path);
 if(paths.length!==p.files.length||new Set(paths).size!==paths.length||!p.files.every(f=>paths.includes(f)))return false;
 return m.entries.every(e=>!!e&&((!m.complete&&typeof e.failure==='string'&&e.failure.length>0)||(!e.failure&&(e.status==='added'||e.status==='modified')&&typeof e.source_oid==='string'&&oid(e.source_oid)&&digest(e.source_sha256)&&digest(e.diff_sha256)&&nonnegative(e.source_bytes)&&nonnegative(e.diff_bytes))));
}
export function PRMaterialPreparation(p:MaterialProps){
 // Mount per exact scope. A changed version, commit, or path set never
 // carries over an Owner confirmation or previously prepared result.
 const key=JSON.stringify([p.projectID,p.projectVersion,p.policyVersion,p.configVersion,p.repositoryID,p.cardID,p.cardVersion,p.head,p.base,p.enabled,p.files]);
 return <MaterialSession key={key} {...p}/>;
}
function MaterialSession(p:MaterialProps){
 const [confirmed,setConfirmed]=useState(false),[busy,setBusy]=useState(false),[error,setError]=useState(''),[manifest,setManifest]=useState<Manifest>();
 const active=useRef(false);
 const ready=p.enabled&&validScope(p)&&positive(p.cardVersion)&&oid(p.head)&&oid(p.base)&&p.head!==p.base&&exactPaths(p.files);
 async function prepare(){
  if(!ready||!confirmed||active.current)return;
  active.current=true;setBusy(true);setError('');setManifest(undefined);
  try{
   const result=await p.client.write<Manifest>('/pr-inspection/'+encodeURIComponent(p.cardID)+'/material',{expected_version:p.cardVersion,head:p.head,base:p.base,paths:[...p.files]},undefined,{},m=>validManifest(m,p),p.projectID);
   if(!validManifest(result,p))throw new Error('材料回执与当前范围不一致');
   setManifest(result);setConfirmed(false);
  }catch{setError('未确认材料准备结果。保留当前范围，请刷新巡检或按同一范围重试；不会派发任务。');}finally{active.current=false;setBusy(false);}
 }
 return <section className="panel" aria-label="固定 PR 材料">
  <h4>固定 PR 材料清单（只读准备）</h4>
  <p>核对本次全部变更文件；Center 按项目保护范围逐文件读取并校验。只保存摘要与失败原因，不保存源码，不授权执行、不派发、不批准。</p>
  <p>Head <code>{p.head}</code><br/>Base <code>{p.base}</code><br/>卡片版本 {p.cardVersion} · 项目版本 {p.projectVersion} · 策略版本 {p.policyVersion} · 巡检配置版本 {p.configVersion}</p>
  <p>本次文件数：{Array.isArray(p.files)?p.files.length:0}（限 1–16 个明确文件，必须覆盖全部当前变更）</p>
  {Array.isArray(p.files)&&p.files.length<=16&&<ul>{p.files.map((path,i)=><li key={i}><code>{path}</code></li>)}</ul>}
  {!ready&&<p role="status">当前比较或完整变更范围未就绪，不能准备。请刷新同仓库开放 PR 的当前巡检；超限或路径不明确不会被扩大或截取。</p>}
  <label><input type="checkbox" disabled={!ready||busy} checked={confirmed} onChange={e=>setConfirmed(e.target.checked)}/> 我已核对全部明确路径与固定 Head/Base，确认本次只读材料准备</label>
  <button disabled={!ready||!confirmed||busy} onClick={()=>void prepare()}>{busy?'正在核对材料…':'准备固定材料清单'}</button>
  {error&&<p role="alert">{error}</p>}
  {manifest&&<div role="status"><p>{manifest.complete?'材料清单完整（不代表审查或测试通过）':'部分材料未核实，不可作为完整准备结果'} · 清单 ID <code>{manifest.id}</code></p>
  <ul>{manifest.entries.map(entry=><li key={entry.path}><code>{entry.path}</code> · {entry.failure?'未核实：'+entry.failure:<>{entry.status} · 源码 {entry.source_bytes} 字节 / 差异 {entry.diff_bytes} 字节 · <details><summary>固定内容摘要</summary><p>Git blob <code>{entry.source_oid}</code><br/>源码 SHA-256 <code>{entry.source_sha256}</code><br/>差异 SHA-256 <code>{entry.diff_sha256}</code></p></details></>}</li>)}</ul></div>}
 </section>;
}

type Scope = { project_id:string; repository_id:number; project_policy_version:number; config_version:number; node_id:string };
type Observation = {scope:Scope;account_id:number;receipt_id:string;observed_at:string;valid_until:string;current:boolean};
type Binding = {scope:Scope;account_id:number;version:number;confirmed_receipt_id:string;confirmed_at:string;expires_at:string;revoked:boolean};
type Record = {card_id:string;binding:Binding;updated_at:string;reason:string};
type Ledger = {node_id:string;card_id?:string;repository_id:number;project_id:string;current_observation?:Observation;existing?:Record;state:string;author_relation:string;shared_observed_account:boolean;independent_execution_verified:boolean};
type PrincipalProps = ProjectScope & {client:ApiClient;cardID:string;cardVersion:number;nodeID:string;previousNodes:string[]};
const stateLabels: {[key:string]:string} = {
 unknown_current_observation:'当前账号观察未知或已过期',
 unconfirmed:'当前观察尚未确认关联',
 owner_binding_matches_observation:'Owner 关联与当前账号观察一致（仅提示）',
};
function scopeMatches(s:Scope,p:PrincipalProps,node:string){
 return s?.project_id===p.projectID&&s.repository_id===p.repositoryID&&s.project_policy_version===p.policyVersion&&s.config_version===p.configVersion&&s.node_id===node;
}
function validLedger(l:Ledger,p:PrincipalProps,node:string){
 if(!l||l.node_id!==node||l.project_id!==p.projectID||l.repository_id!==p.repositoryID||l.independent_execution_verified!==false||typeof l.state!=='string'||typeof l.shared_observed_account!=='boolean')return false;
 if(l.existing){const b=l.existing.binding;if(!b||!positive(b.version)||!positive(b.account_id)||typeof b.revoked!=='boolean'||b.scope?.node_id!==node||b.scope?.project_id!==p.projectID||b.scope?.repository_id!==p.repositoryID)return false;}
 const o=l.current_observation;
 return !o||(scopeMatches(o.scope,p,node)&&positive(o.account_id)&&typeof o.receipt_id==='string'&&!!o.receipt_id&&typeof o.current==='boolean'&&Number.isFinite(Date.parse(o.valid_until)));
}
export function PRPrincipalAssociation(p:PrincipalProps){
 const key=JSON.stringify([p.projectID,p.projectVersion,p.policyVersion,p.configVersion,p.repositoryID,p.cardID,p.cardVersion,p.nodeID,p.previousNodes]);
 return <AssociationSession key={key} {...p}/>;
}
function AssociationSession(p:PrincipalProps){
 const nodes=[...new Set([p.nodeID,...p.previousNodes].filter(Boolean))];
 const [node,setNode]=useState(p.nodeID||nodes[0]||'');
 return <section className="panel" aria-label="Owner 巡检账号关联">
  <h4>Owner 巡检账号关联（仅提示）</h4>
  <p>记录属于本项目、仓库和主机的只读账号观察。账号相同提示共用身份；即使账号不同，也不证明独立执行、正式审批或审查权限。此处不授予任务或合并权。</p>
  {!nodes.length?<p>尚无明确归属节点，账号未知。</p>:<>
  <label>记录的主机 <select value={node} onChange={e=>setNode(e.target.value)}>{nodes.map(id=><option key={id} value={id}>{id}{id===p.nodeID?'（当前主责）':'（历史主责）'}</option>)}</select></label>
  <LedgerSession key={node} {...p} selected={node}/>
  </>}
 </section>;
}
function LedgerSession(p:PrincipalProps&{selected:string}){
 const node=p.selected,currentNode=node===p.nodeID,path='/pr-inspection-principals/'+encodeURIComponent(node);
 const [ledger,setLedger]=useState<Ledger>(),[error,setError]=useState(''),[busy,setBusy]=useState(false),[reason,setReason]=useState(''),[seconds,setSeconds]=useState(3600),[ack,setAck]=useState(''),[refresh,setRefresh]=useState(0);
 const active=useRef(false),epoch=useRef(0);
 useEffect(()=>{
  const controller=new AbortController();let live=true,pending=false;
  async function read(){
   if(pending||active.current||!validScope(p))return;pending=true;const readEpoch=epoch.current;
   try{const got=await p.client.read<Ledger>(path+(currentNode?'?card_id='+encodeURIComponent(p.cardID):''),controller.signal);if(!live||active.current||epoch.current!==readEpoch)return;if(!validLedger(got,p,node))throw new Error('scope');setLedger(got);setError('');}
   catch{if(live&&!controller.signal.aborted&&!active.current&&epoch.current===readEpoch){setLedger(undefined);setAck('');setError('账号关联无法核对或旧版不支持。不能推断独立性。');}}
   finally{pending=false;}
  }
  void read();const timer=window.setInterval(read,5000);return()=>{live=false;controller.abort();window.clearInterval(timer);};
 },[p.client,path,currentNode,p.cardID,p.projectID,p.repositoryID,p.policyVersion,p.configVersion,p.projectVersion,node,refresh]);
 const o=ledger?.current_observation,b=ledger?.existing?.binding;
 const fresh=!!o&&o.current&&scopeMatches(o.scope,p,node)&&Date.parse(o.valid_until)>Date.now()&&currentNode&&ledger?.card_id===p.cardID;
 const expired=!!b&&Date.parse(b.expires_at)<=Date.now();
 const canConfirm=!!ledger&&fresh&&validScope(p)&&Number.isInteger(seconds)&&seconds>=60&&seconds<=86400;
 const canRevoke=!!ledger&&!!b&&!b.revoked&&validScope(p);
 const key=JSON.stringify([node,ledger?.project_id,ledger?.repository_id,b?.version??0,o?.receipt_id??'',o?.account_id??0,p.policyVersion,p.configVersion]);
 async function change(action:'confirm'|'revoke'){
  if(active.current||ack!==key||!reason.trim()||reason.length>1000||!(action==='confirm'?canConfirm:canRevoke)||!ledger)return;
  const body={action,expected_version:b?.version??0,expected_project_id:p.projectID,expected_repository_id:p.repositoryID,expected_policy_version:p.policyVersion,expected_config_version:p.configVersion,reason:reason.trim(),...(action==='confirm'&&o?{card_id:p.cardID,expected_receipt_id:o.receipt_id,expected_account_id:o.account_id,lifetime_seconds:seconds}:{})};
  active.current=true;epoch.current++;setBusy(true);setError('');
  try{
   const valid=(r:Record)=>!!r?.binding&&r.binding.version===body.expected_version+1&&r.binding.scope?.node_id===node&&r.binding.scope?.project_id===p.projectID&&r.binding.scope?.repository_id===p.repositoryID&&(action==='revoke'?r.binding.revoked===true:r.binding.revoked===false&&r.card_id===p.cardID&&r.binding.confirmed_receipt_id===o?.receipt_id&&r.binding.account_id===o?.account_id);
   const record=await p.client.write<Record>(path,body,undefined,{},valid,p.projectID);
   if(!valid(record))throw new Error('回执不一致');
   setAck('');setReason('');setLedger(undefined);setRefresh(v=>v+1);
  }catch{setError('未确认更新结果。请重新核对后再决定；未授予任何执行或审查权。');setAck('');setLedger(undefined);}
  finally{active.current=false;setBusy(false);}
 }
 return <>
  <button disabled={busy} onClick={()=>{setLedger(undefined);setAck('');setRefresh(v=>v+1);}}>重新核对账号关联</button>
  {error&&<p role="alert">{error}</p>}
  {!ledger&&!error&&<p>等待账号记录…</p>}
  {ledger&&<>
   <p>项目 <code>{p.projectID}</code> · 仓库 ID {p.repositoryID} · 策略版本 {p.policyVersion} · 巡检配置版本 {p.configVersion}</p>
   <p>{!fresh?'当前账号观察未知或已过期':stateLabels[ledger.state]??'当前观察与既有记录待复核'}{fresh&&ledger.shared_observed_account&&' · 观察到共用 GitHub 账号或与作者相同'}</p>
   {fresh&&o&&<p>观察账号 ID {o.account_id} · 回执 <code>{o.receipt_id}</code> · 最近接收 {stamp(o.observed_at)} · 本次观察有效至 {stamp(o.valid_until)}</p>}
   {b&&<p>已有关联版本 {b.version} · 历史账号 ID {b.account_id} · {b.revoked?'已撤销':expired?'已过期':'记录未撤销（不是独立审查证明）'} · 确认 {stamp(b.confirmed_at)} · 到期 {stamp(b.expires_at)}</p>}
   {!b&&<p>尚无 Owner 关联记录。</p>}
   {(canConfirm||canRevoke)&&<>
    <label>确认或撤销原因 <input value={reason} maxLength={1000} disabled={busy} onChange={e=>{setReason(e.target.value);setAck('');}}/></label>
    {canConfirm&&<label>关联有效期（秒） <input type="number" min={60} max={86400} step={1} value={seconds} disabled={busy} onChange={e=>{setSeconds(Number(e.target.value));setAck('');}}/></label>}
    <label><input type="checkbox" disabled={busy} checked={ack===key} onChange={e=>setAck(e.target.checked?key:'')}/> 我已核对记录版本与观察，确认仅变更本机账号关联记录</label>
    <div className="actions">
     {canConfirm&&<button disabled={busy||ack!==key||!reason.trim()} onClick={()=>void change('confirm')}>确认账号关联（仅提示）</button>}
     {canRevoke&&<button disabled={busy||ack!==key||!reason.trim()} onClick={()=>void change('revoke')}>撤销账号关联</button>}
    </div>
   </>}
  </>}
 </>;
}
