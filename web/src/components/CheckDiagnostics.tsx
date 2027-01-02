import type { CheckResult } from '../api.generated';
const stages:Record<string,string>={inputs:'输入路径预检',runtime_preflight:'运行时版本预检',command_start:'进程启动',command_execution:'命令执行'};
export function CheckDiagnostics({check}:{check:CheckResult}){
  const d=check.diagnostic;
  if(!d)return <small>历史记录未提供执行环境及断言证据。</small>;
  return <div className="muted">
    <small>阶段：{stages[d.stage]??d.stage} · 工作目录：隔离工作区 {d.working_directory} · {d.assertion_state==='not_reached'?'未进入断言':'是否进入断言尚无可信证据'}</small>
    {d.runtime&&<small>运行时：{d.runtime} · {d.runtime_version??'尚未核实版本'}</small>}
    {d.failure_kind&&<small>失败分类：{d.failure_kind}</small>}
    {d.required_paths?.length?<small>已声明输入：{d.required_paths.join('、')}</small>:null}
  </div>;
}
