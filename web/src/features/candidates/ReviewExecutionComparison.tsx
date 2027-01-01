import type { Candidate, Snapshot } from '../../api.generated';
const results:Record<string,string>={preparation_failed:'沙箱准备失败（未观察到断言）',assertion_failed:'断言失败',command_passed:'命令退出 0（不代表原注册检查）',command_failed:'命令失败，阶段未知',output_missing:'缺少输出，不能判断'};
const assertions:Record<string,string>={assertion_error_reported:'实际输出报告断言错误',test_cases_reported:'实际输出报告测试用例',not_observed:'未观察到断言',unknown:'断言入口未知'};
function safeRegisteredArgs(args:string[]|null|undefined):string[]{
 let secretNext=false;
 return (args??[]).map(v=>{
  if(secretNext){secretNext=false;return '[redacted]';}
  if(/^--(?:token|password|secret|api-key|apikey|authorization|access-token|refresh-token)$/i.test(v))secretNext=true;
  return v.replace(/(?:gh[pousr]_[a-z0-9_]+|github_pat_[a-z0-9_]+|(?:own_|node_|chat_|sk-)[a-z0-9_-]+|(?:bearer|basic)\s+[a-z0-9._~+/=:-]+|https?:\/\/[^\s/@]+:[^\s/@]+@|(?:authorization|token|password|api[_-]?key|secret)\s*[:=]\s*[^\s,;]+)/gi,'[redacted]');
 });
}
export function ReviewExecutionComparison({candidate,snapshot}:{candidate:Candidate;snapshot:Snapshot}){
 const validation=snapshot.runs?.find(r=>r.id===candidate.check_run_id&&r.base===candidate.commit&&r.candidate_id===candidate.id&&r.kind==='validation'&&r.check_plan_digest===candidate.check_plan?.digest);
 const reviews=(snapshot.runs??[]).filter(r=>r.kind==='review'&&r.candidate_id===candidate.id&&r.base===candidate.commit&&r.review_command_observations?.length);
 if(!reviews.length)return candidate.review?<p className="muted">没有此候选的审查沙箱命令观察；不能推断原命令或兼容命令已执行。</p>:null;
 return <section className="detail-section" aria-label="检查执行环境对照"><h3>注册检查与审查沙箱对照</h3>
 <p>两类执行主体、权限及参数独立记录。兼容命令退出 0 不代表原注册命令通过；不会扩大目录权限。</p>
 {validation?<div><h4>中心注册验证 · {validation.node_id}</h4><p>Run {validation.id} · {validation.tool} · {validation.state}</p>
 {(candidate.check_plan?.checks??[]).map((check,i)=>{
   const out=validation.check_results?.[i]?.output??'';
   const runtime=out.match(/Node\.js\s+(v[0-9]+\.[0-9]+\.[0-9]+)/i)?.[1];
   const assertion=/AssertionError|ERR_ASSERTION/i.test(out)?'实际输出报告断言错误':/^# tests [1-9][0-9]*\s*$/m.test(out)?'实际输出报告测试用例':'断言入口未知';
   return <div key={i}><p><code>{check.command} {JSON.stringify(safeRegisteredArgs(check.args))}</code> · exit {validation.check_results?.[i]?.exit_code??'未记录'}</p><p>注册运行时：{runtime||'版本未记录'} · {out?assertion:'缺少输出，不能判断'}</p></div>
 })}</div>:<p>当前固定计划的原注册验证回执无法核对。</p>}
 {reviews.map(run=><div key={run.id}><h4>独立审查沙箱 · {run.node_id} · {run.tool}</h4><a href={'#runs?id='+encodeURIComponent(run.id)}>查看原审查运行 →</a>
 {run.review_command_observations?.map((obs,i)=><div key={i} className="panel"><p>{results[obs.result]??obs.result} · exit {obs.exit_code}</p><p>运行时：{obs.runtime} · {obs.exact_test_args?.length?'安全完整 Node 测试参数：'+obs.exact_test_args.join(' '):'已识别参数（不代表完整命令）：'+(obs.parameters?.join(' ')||'未记录')}</p><p>路径类别：{obs.path_category==='parent_resolution'?'已核对父目录解析':obs.path_category==='module_resolution'?'模块/路径解析（父目录未核实）':'未知'} · {assertions[obs.assertion_evidence]??obs.assertion_evidence}</p><details><summary>脱敏命令 / 输出摘要（原始日志保留本机）</summary><code>{obs.command_sha256}</code><p>{obs.output_sha256||'无输出摘要'}</p></details></div>)}</div>)}</section>;
}
