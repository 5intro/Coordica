import { useCallback, useEffect, useRef, useState } from 'react';
import type { Node } from '../api.generated';
import { ApiClient, ApiError } from '../api/client';
import { formalHistoryCodeLabel } from './FormalExecutionHistory';

type Report = { basic_ready:boolean; ready:boolean; code:string; process_exit:number; tree_stopped:boolean; command_verified:boolean; approval_observation:string };
type View = { state:'idle'|'running'|'complete'; role?:string; code?:string; report:Report };
type Received = {view:View; at:number};
type Props = {node:Node;client?:ApiClient;refresh?:()=>void;allowed?:boolean;canStart?:boolean;blockedReason?:string};
const reasons: Record<string,string> = {
  windows_helper_canceled:'辅助程序启动已取消',
  windows_helper_init_failed:'辅助程序初始化失败，请核对本机代理与沙箱配置',
  windows_command_not_started:'内部命令没有取得执行成功证据',
  windows_approval_policy_mismatch:'实际审批策略与预期 never 不一致',
  formal_execution_failed:'正式 Agent 执行失败',
  formal_command_unverified:'没有实际命令回读证据',
  formal_approval_unverified:'命令通过，但旧审批冲突仍未得到实际策略证据',
  windows_sandbox_write_failed:'未验证真实写入',
  windows_sandbox_readonly_violation:'只读隔离未通过',
  windows_sandbox_config:'Windows 沙箱配置未通过',
  windows_sandbox_proxy_config:'Windows 沙箱代理配置未通过',
  windows_network:'Windows 沙箱网络未通过',
  windows_execution_unready:'正式执行环境未就绪',
  windows_command_denied:'命令执行被拒绝',
  unsupported:'本机不支持此正式执行诊断',
};
const path='/local/formal-execution';
export const formalDiagnosticReadTimeoutMs=8000;
export function windowsFormalDiagnostic(node:Node){return /^windows(?:[\/-]|$)/i.test(node.platform);}
function validView(value:unknown):value is View {
 if(!value||typeof value!=='object')return false;
 const v=value as View;
 if(!['idle','running','complete'].includes(v.state)||v.role!==undefined&&!['implement','review'].includes(v.role)||v.state!=='idle'&&!v.role||v.code!==undefined&&typeof v.code!=='string')return false;
 const r=v.report;
 return !!r&&typeof r.basic_ready==='boolean'&&typeof r.ready==='boolean'&&typeof r.code==='string'&&Number.isSafeInteger(r.process_exit)&&typeof r.tree_stopped==='boolean'&&typeof r.command_verified==='boolean'&&['','matches','mismatch','not_reported'].includes(r.approval_observation)&&(!r.ready||r.command_verified&&r.tree_stopped);
}
function readFailure(e:unknown){
 if(e instanceof ApiError){
  if(e.status===403||e.status===401||e.code==='forbidden'||e.code==='unauthorized')return '无权读取本机正式诊断（HTTP '+(e.status===401?401:403)+'）。请从本机工作台打开，中心端需 Owner 权限。';
  if(e.status===404)return '本机正式诊断接口未提供（HTTP 404）。可能是旧版程序或当前启动方式未启用诊断，请检查本机运行版本。';
  if(e.status===408||e.status===504)return '读取本机正式诊断状态超时（HTTP '+e.status+'）。请确认程序正在运行后重试读取。';
  if(e.code==='invalid_response'||e.code==='incompatible_response')return '本机正式诊断返回格式无效或与当前版本不兼容，请核对并更新本机程序。';
  if(e.status===0)return '本机诊断服务未响应。请确认本机程序仍在运行后重试读取。';
  if(e.status>=500)return '本机诊断服务读取失败（HTTP '+e.status+'）。请稍后重试读取。';
 }
 return '无法读取本机正式诊断状态，请核对本机程序后重试读取。';
}
function startFailure(e:unknown){
 if(e instanceof ApiError&&(e.status===401||e.status===403||e.status===404))return readFailure(e);
 if(e instanceof ApiError&&e.status===409)return '正式诊断未启动：请核对本机空闲、原模型和推理强度。';
 return '未确认正式诊断启动结果。请先重试读取状态，确认没有运行中的诊断，再决定是否重新启动。';
}
const stamp=(at:number)=>new Date(at).toLocaleString();
export function FormalExecutionDiagnostic(p:Props) {
 if(!windowsFormalDiagnostic(p.node))return null;
 if(!p.client||p.allowed===false||p.node.revoked)return <section className="panel" aria-label="正式 Codex 执行诊断"><h3>正式 Codex 执行诊断</h3><p role="status">{p.blockedReason??'本机没有读取正式诊断的可用入口。请联系 Owner 核对权限或从本机工作台打开。'}</p><p className="muted">此入口不会读取其他主机或启动模型。</p></section>;
 return <DiagnosticSession key={p.node.id} node={p.node} client={p.client} refresh={p.refresh} canStart={p.canStart!==false}/>;
}
function DiagnosticSession({node,client,refresh,canStart}:{node:Node;client:ApiClient;refresh?:()=>void;canStart:boolean}) {
 const [latest,setLatest]=useState<Received>(),[completed,setCompleted]=useState<Received>(),[error,setError]=useState(''),[startError,setStartError]=useState(''),[readBusy,setReadBusy]=useState(false),[startBusy,setStartBusy]=useState(false),[current,setCurrent]=useState(false);
 const [role,setRole]=useState('implement'),[original,setOriginal]=useState(true);
 const pending=useRef<AbortController|undefined>(undefined),starting=useRef(false),epoch=useRef(0),mounted=useRef(false);
 const config=node.tools?.find(t=>t.tool==='codex');
 function accept(v:View){const received={view:v,at:Date.now()};setLatest(received);if(v.state==='complete')setCompleted(received);setCurrent(true);setError('');}
 const read=useCallback(async()=>{
   if(pending.current||starting.current||!mounted.current)return;
   const controller=new AbortController(),token=epoch.current;pending.current=controller;setReadBusy(true);
   let timedOut=false;
   const timer=window.setTimeout(()=>{timedOut=true;controller.abort();if(pending.current===controller)pending.current=undefined;if(mounted.current&&epoch.current===token){setCurrent(false);setError('读取本机正式诊断状态超时。重试读取不会启动模型。');setReadBusy(false);}},formalDiagnosticReadTimeoutMs);
   try{
    const value=await client.read<unknown>(path,controller.signal);
    if(!mounted.current||controller.signal.aborted||token!==epoch.current)return;
    if(!validView(value)){setCurrent(false);setError('本机正式诊断返回格式无效或与当前版本不兼容，请核对并更新本机程序。');return;}
    accept(value);
   }catch(e){if(mounted.current&&token===epoch.current&&!controller.signal.aborted&&!timedOut){setCurrent(false);setError(readFailure(e));}}
   finally{window.clearTimeout(timer);if(pending.current===controller){pending.current=undefined;if(mounted.current)setReadBusy(false);}}
 },[client]);
 useEffect(()=>{
   mounted.current=true;epoch.current++;starting.current=false;setStartBusy(false);setReadBusy(false);setLatest(undefined);setCompleted(undefined);setCurrent(false);setError('');setStartError('');
   void read();const timer=window.setInterval(()=>void read(),2500);
   return()=>{mounted.current=false;epoch.current++;pending.current?.abort();pending.current=undefined;window.clearInterval(timer);};
 },[read]);
 const view=latest?.view;
 const launchReady=canStart&&current&&!!view&&view.state!=='running'&&!startBusy&&!readBusy;
 async function start(){
   if(!launchReady||starting.current)return;
   starting.current=true;epoch.current++;pending.current?.abort();pending.current=undefined;setReadBusy(false);setStartBusy(true);setStartError('');setError('');setCurrent(false);
   const token=epoch.current;
   try{
    const next=await client.write<unknown>(path,{role,model:original?'':config?.model??'',effort:original?'':config?.reasoning_effort??''},undefined,{'X-Coordica-Local':'1'},validView,node.id);
    if(!mounted.current||token!==epoch.current)return;
    if(!validView(next)||next.state==='idle'){setStartError('未确认正式诊断启动回执（格式无效）。请先重试读取状态。');return;}
    accept(next);refresh?.();
   }catch(e){if(mounted.current&&token===epoch.current)setStartError(startFailure(e));}
   finally{if(mounted.current&&token===epoch.current){starting.current=false;setStartBusy(false);void read();}}
 }
 const result=current&&view?.state==='complete'?latest:completed;
 return <section className="panel" aria-label="正式 Codex 执行诊断"><h3>正式 Codex 执行诊断</h3>
   <p>实际使用任务启动入口，在隔离合成工作区验证命令。仅主动点击「运行正式诊断」时使用一次短模型请求，不创建业务任务或扣返修次数。刷新或重试读取仅查询本机状态。</p>
   <div className="actions"><button className="secondary" disabled={readBusy||startBusy} onClick={()=>void read()}>{readBusy?'正在读取诊断状态…':'重试读取诊断状态（不运行模型）'}</button>
    <select aria-label="诊断角色" value={role} onChange={e=>setRole(e.target.value)} disabled={!launchReady}><option value="implement">开发 · workspace-write</option><option value="review">独立审查 · read-only</option></select>
    <label><input type="checkbox" checked={original} onChange={e=>setOriginal(e.target.checked)} disabled={!launchReady}/>使用原失败参数（无原记录时沿用默认）</label>
    <button className="secondary" disabled={!launchReady} onClick={()=>void start()}>{startBusy||current&&view?.state==='running'?'正在执行诊断…':'运行正式诊断'}</button></div>
   {error&&<p className="hold" role="alert">{error}</p>}{startError&&<p className="hold" role="alert">{startError}</p>}
   {!canStart&&<p role="status">当前节点状态或授权尚未重新核对，禁止启动正式诊断。仍可重试读取本机状态。</p>}
   {!current&&!error&&<p role="status">尚未核对当前诊断状态，暂不能启动正式诊断。</p>}
   {latest&&<p className="muted">上次成功读取本机诊断状态：{stamp(latest.at)}{!current?'（历史状态，当前不可确认）':''}</p>}
   {current&&view?.state==='idle'&&<p>本机尚无正式诊断结果。</p>}
   {current&&view?.state==='running'&&<p role="status">本机已有正式诊断正在执行，等待停止与回执。</p>}
   {result&&<div className="runner-evidence"><p>{current&&view?.state==='complete'?'当前正式诊断结果':'上次完成结果（历史记录，不能代表当前状态）'} · 本机页面接收于 {stamp(result.at)}</p><strong>{result.view.role==='review'?'独立审查':'开发'} · {result.view.code?'诊断未完成':result.view.report.ready?'正式命令已核验':Object.hasOwn(reasons,result.view.report.code)?reasons[result.view.report.code]:formalHistoryCodeLabel(result.view.report.code)}</strong>
     <small>基础隔离：{result.view.report.basic_ready?'通过':'未确认'} · 正式回读：{result.view.report.command_verified?'通过':'未确认'} · 外层退出：{result.view.report.process_exit} · 停止：{result.view.report.tree_stopped?'已确认':'待核对'}</small>
     <small>生效审批：{result.view.report.approval_observation==='matches'?'与 never 一致':result.view.report.approval_observation==='mismatch'?'与 never 不一致':'CLI 未报告，不能核实'}</small>
     {current&&view?.state==='complete'&&result.view.report.ready&&<small>已请求重新核对本机基础隔离；原业务任务仍沿用既有恢复流程。</small>}</div>}
 </section>;
}
