import type { Node } from '../api.generated';

// Wire field is optional and negotiated; older Center/Runner pairs may omit
// it. Do not infer a failure or successful current role proof from absence.
type Role = 'implement'|'review';
type Source = 'task'|'diagnostic';
type Observation = Record<string,unknown>;
const roles:Role[]=['implement','review'];
const codeLabels:Record<string,string>={
 ready:'正式诊断已核验',windows_helper_timeout:'Windows 辅助程序启动超时',formal_execution_timeout:'正式执行超时',formal_execution_canceled:'正式执行已取消',formal_stop_unconfirmed:'未确认执行树停止',formal_process_nonzero:'外层进程异常退出',windows_helper_canceled:'Windows 辅助程序启动被取消',windows_helper_init_failed:'Windows 辅助程序初始化失败',windows_command_not_started:'内部命令未取得执行成功证据',windows_approval_policy_mismatch:'实际审批策略与预期不一致',windows_command_denied:'命令被拒绝',windows_execution_unready:'执行环境未就绪',windows_sandbox_probe_failed:'沙箱探测失败',windows_network:'沙箱环境网络错误',windows_proxy_inheritance:'代理变量继承不符合预期',windows_sandbox_read_failed:'工作区读取未核验',windows_sandbox_write_failed:'工作区写入未核验',windows_sandbox_read_only_failed:'只读隔离未通过',windows_sandbox_readonly_violation:'只读隔离校验失败',formal_execution_failed:'正式执行失败',formal_command_failed:'内部命令失败',formal_command_unverified:'无真实命令回读证据',formal_basic_unverified:'基础隔离未核验',formal_approval_unverified:'生效审批策略未核验',formal_configuration_changed:'本机配置变化，原诊断需重新核验',diagnostic_unavailable:'诊断未完成',unsupported:'本机不支持此诊断',caller_canceled:'调用方取消',caller_timeout:'调用方超时',
};
const stageLabels:Record<string,string>={cli_launch:'CLI 启动',basic_preflight:'基础预检',formal_command:'正式命令执行',approval_policy:'审批策略核对',formal_process:'外层进程结算',formal_verification:'正式诊断核验'};
const evidenceLabels:Record<string,string>={process_start:'本机进程启动记录',basic_preflight:'基础预检记录',command_event:'内部命令事件',tool_error:'工具错误事件',turn_context:'CLI 回合上下文',process_wait:'进程等待回执',formal_probe:'正式诊断探针'};
function known(value:unknown,map:Record<string,string>){return typeof value==='string'&&Object.hasOwn(map,value)?`${map[value]}（${value}）`:'未知或未报告';}
export function formalHistoryCodeLabel(value:unknown){return known(value,codeLabels);}
function record(value:unknown):Observation|undefined{return value&&typeof value==='object'&&!Array.isArray(value)?value as Observation:undefined;}
function stamp(value:unknown){return typeof value==='string'&&/^\d{4}-\d\d-\d\dT/.test(value)&&Number(value.slice(0,4))>=2000&&Number.isFinite(Date.parse(value))?new Date(value).toLocaleString():'未知或未报告';}
function exit(value:unknown){return typeof value==='number'&&Number.isSafeInteger(value)&&value>=-2147483648&&value<=4294967295?String(value):'未报告';}
function runID(value:unknown){return typeof value==='string'&&/^run_[a-zA-Z0-9_-]{1,124}$/.test(value)?value:undefined;}
function approval(value:unknown){return value==='matches'?'与 never 一致':value==='mismatch'?'与 never 不一致':'未报告，不能核实';}

function HistoryRecord({raw,source}:{raw:unknown;source:Source}){
 const v=record(raw);
 if(!v)return <p className="muted">尚未报告此类历史。</p>;
 // Source is a finite negotiated tag. Do not interpret a record from the
 // wrong stream or show arbitrary new fields/strings from a remote report.
 if(v.source!==source)return <p className="hold">记录来源无法核对，不展示该条历史。</p>;
 const id=source==='task'?runID(v.run_id):runID(v.recovery_run_id);
 const verified=source==='diagnostic'&&v.ready===true&&v.code==='ready'&&v.tree_stopped===true&&v.command_verified===true;
 const result=v.code==='ready'&&!verified?'记录状态不一致，不能作为成功证据':formalHistoryCodeLabel(v.code);
 return <div className="runner-evidence">
  <p>{source==='task'?'来源：原业务任务故障':'来源：独立正式诊断（非业务执行）'} · {stamp(v.observed_at)}</p>
  <p>{source==='task'?'故障原因':'诊断结果'}：{result}{verified?'；该次历史诊断已核验，不代表当前任务成功':''}</p>
  {id&&<p>{source==='task'?'原 Run':'关联恢复 Run'}：<code>{id}</code></p>}
  <small>发生阶段：{known(v.stage,stageLabels)} · 证据来源：{known(v.evidence_source,evidenceLabels)}</small>
  <small>内部命令退出码：{exit(v.internal_exit)} · 外层进程退出码：{exit(v.process_exit)}</small>
  <small>命令回读：{v.command_verified===true?'已核验':'未确认'} · 进程树停止：{v.tree_stopped===true?'已确认':'未确认'} · 生效审批：{approval(v.approval_observation)}</small>
 </div>;
}
export function FormalExecutionHistory({node,stale}:{node:Node;stale:boolean}){
 if(!/^windows(?:[\/-]|$)/i.test(node.platform))return null;
 const raw=(node as Node & {formal_history?:unknown}).formal_history;
 const entries=Array.isArray(raw)?raw:[];
 return <section className="panel" aria-label="正式执行历史（按角色）"><h3>正式执行历史（按角色）</h3>
  <p className="muted">原任务故障与最近独立诊断分别保存；诊断成功不会覆盖原故障。历史报告不是当前可执行、任务验收或合并证明。</p>
  {stale&&<p className="hold">上次成功取得的历史报告，当前节点状态未核实。</p>}
  {!Array.isArray(raw)&&<p className="muted">尚未取得独立历史字段（旧版或未上报）；不能推断无故障。</p>}
  {roles.map(role=>{
   const matches=entries.map(record).filter(v=>v?.role===role);
   const h=matches.length===1?matches[0]:undefined;
   return <div key={role} className="run-detail"><h4>{role==='implement'?'开发 · workspace-write':'独立审查 · read-only'}</h4>
    {matches.length>1?<p className="hold">重复角色记录，历史无法核对。</p>:<><h5>最近原任务故障</h5><HistoryRecord raw={h?.last_task_failure} source="task"/><h5>最近正式诊断</h5><HistoryRecord raw={h?.last_diagnostic} source="diagnostic"/></>}
   </div>;
  })}
 </section>;
}
