import { useEffect, useState } from 'react';
import type { Node } from '../api.generated';
import { ApiClient } from '../api/client';

type Report = { basic_ready:boolean; ready:boolean; code:string; process_exit:number; tree_stopped:boolean; command_verified:boolean; approval_observation:string };
type View = { state:'idle'|'running'|'complete'; role?:string; code?:string; report:Report };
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
};
export function FormalExecutionDiagnostic({node,client,refresh}:{node:Node;client:ApiClient;refresh:()=>void}) {
  const [view,setView]=useState<View>();const [error,setError]=useState('');const [busy,setBusy]=useState(false);
  const [role,setRole]=useState('implement');
  const [original,setOriginal]=useState(true);
  const config=node.tools?.find(t=>t.tool==='codex');
  useEffect(()=>{
    let alive=true;
    const read=async()=>{try {const v=await client.read<View>('/local/formal-execution');if(alive)setView(v);}catch {if(alive)setView(undefined);}};
    void read();const t=window.setInterval(()=>void read(),2500);
    return()=>{alive=false;window.clearInterval(t);};
  },[client]);
  async function start(){
    setBusy(true);setError('');
    try {
      const next=await client.write<View>('/local/formal-execution',{role,model:original?'':config?.model??'',effort:original?'':config?.reasoning_effort??''},undefined,{'X-Coordica-Local':'1'});
      setView(next);refresh();
    }catch(e){setError(e instanceof Error?e.message:'无法启动正式诊断');}
    finally{setBusy(false);}
  }
  if(!/^windows(?:[\/-]|$)/i.test(node.platform)||!view)return null;
  return <section className="panel"><h3>正式 Codex 执行诊断</h3>
    <p>实际使用任务启动入口，在隔离合成工作区验证命令。仅主动点击时使用一次短模型请求，不创建业务任务或扣返修次数。</p>
    <div className="actions"><select aria-label="诊断角色" value={role} onChange={e=>setRole(e.target.value)} disabled={busy||view.state==='running'}><option value="implement">开发 · workspace-write</option><option value="review">独立审查 · read-only</option></select>
    <label><input type="checkbox" checked={original} onChange={e=>setOriginal(e.target.checked)} disabled={busy||view.state==='running'}/>使用原失败参数（无原记录时沿用默认）</label>
    <button className="secondary" disabled={busy||view.state==='running'} onClick={()=>void start()}>{view.state==='running'?'正在执行诊断…':'运行正式诊断'}</button></div>
    {error&&<p className="hold">{error}</p>}
    {view.state==='complete'&&<div className="runner-evidence"><strong>{view.role==='review'?'独立审查':'开发'} · {view.code?'诊断未完成':view.report.ready?'正式命令已核验':reasons[view.report.code]??view.report.code}</strong>
      <small>基础隔离：{view.report.basic_ready?'通过':'未确认'} · 正式回读：{view.report.command_verified?'通过':'未确认'} · 外层退出：{view.report.process_exit} · 停止：{view.report.tree_stopped?'已确认':'待核对'}</small>
      <small>生效审批：{view.report.approval_observation==='matches'?'与 never 一致':view.report.approval_observation==='mismatch'?'与 never 不一致':'CLI 未报告，不能核实'}</small>
      {view.report.ready&&<small>已请求重新核对本机基础隔离；原业务任务仍沿用既有恢复流程。</small>}</div>}
  </section>;
}
