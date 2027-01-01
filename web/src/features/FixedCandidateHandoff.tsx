import { useState } from 'react';
import type { Candidate, FixedCandidateHandoffRequest, FixedHandoffReconfirmRequest, FixedHandoffPreview, Snapshot, Task } from '../api.generated';
import { ApiClient, messageOf } from '../api/client';
import { short, time } from '../components/ui';

export function FixedCandidateHandoff({task,candidate:explicit,snapshot,client,refresh,stale=false}:{task:Task;candidate?:Candidate;snapshot:Snapshot;client:ApiClient;refresh:()=>void;stale?:boolean}){
 const candidates=(snapshot.candidates??[]).filter(c=>c.task_id===task.id&&!!c.commit&&c.authorization_version===task.authorization_version&&['rejected','reviewing','ready_to_land','prechecking','validating'].includes(c.state));
 const candidate=explicit??candidates.find(c=>c.id===task.current_candidate_id)??candidates.filter(c=>c.state==='rejected').sort((a,b)=>b.created_at.localeCompare(a.created_at))[0];
 const history=(snapshot.fixed_candidate_handoffs??[]).filter(h=>h.task_id===task.id);
 const latest=history.find(h=>h.authorization_version===task.authorization_version&&!history.some(n=>n.supersedes_id===h.id));
 const reconfirmable=!!latest&&task.state==='ready'&&!task.current_run_id&&!task.current_candidate_id&&task.reserved_seconds===0&&['paused','human_decision'].includes(task.hold_reason)&&!(snapshot.runs??[]).some(r=>r.task_id===task.id&&r.authorization_version===task.authorization_version);
 const source=(snapshot.runs??[]).find(r=>r.id===candidate?.source_run_id);
 const nodes=(snapshot.nodes??[]).filter(n=>n.id!==source?.node_id&&!n.revoked&&!n.disabled_new_work&&!n.draining&&n.fixed_handoff_version===1&&n.capabilities?.some(c=>c.tool===task.tool&&c.available&&c.structured&&c.cancel));
 const nodeLabel=(id:string)=>{const n=snapshot.nodes?.find(n=>n.id===id);return n? n.name+' · '+id:id};
 const [target,setTarget]=useState(''),[reason,setReason]=useState(''),[extra,setExtra]=useState(false);
 const [confirmedMain,setConfirmedMain]=useState('');
 const [preview,setPreview]=useState<FixedHandoffPreview>(),[busy,setBusy]=useState(false),[notice,setNotice]=useState(''),[error,setError]=useState('');
 const exhausted=Boolean(task.current_candidate_id&&task.repairs>=task.max_repairs);
 const eligible=Boolean(candidate&&candidates.some(c=>c.id===candidate.id)&&source?.quiescent&&!task.current_run_id&&task.reserved_seconds===0&&!task.scope_continuation&&!['draft','cancelled','integrated','verified'].includes(task.state));
 function request():FixedCandidateHandoffRequest{
  return {expected_version:task.version,candidate_id:candidate!.id,candidate_version:candidate!.version,expected_commit:candidate!.commit,expected_main:candidate!.main,...(confirmedMain?{expected_current_main:confirmedMain}:{}),target_node_id:target,extra_repair:extra,reason:reason.trim()};
 }
 const verified=preview?.candidate_id===candidate?.id&&preview?.candidate_version===candidate?.version&&preview?.task_version===task.version&&(preview.current_main===preview.candidate_main||confirmedMain===preview.current_main);
 async function inspect(){if(!eligible)return;setBusy(true);setError('');setPreview(undefined);setConfirmedMain('');try{setPreview(await client.query<FixedHandoffPreview>(`/tasks/${encodeURIComponent(task.id)}/fixed-handoff-preview`,request()));}catch(e){setError(messageOf(e));}finally{setBusy(false);}}
 async function handoff(){
  if(!verified||!eligible||!target||!reason.trim()||exhausted!==extra||busy||stale)return;
  if(!window.confirm('确认将同一固定候选及原授权转交所选主机？旧执行、测试和审查保留；新任务保持暂停，需另行恢复并重新验证审查。'))return;
  setBusy(true);setError('');setNotice('');
  try{await client.write<Task>(`/tasks/${encodeURIComponent(task.id)}/fixed-handoff`,request());setNotice('交接已记录，原成果保留。刷新任务后按需恢复派发。');setPreview(undefined);refresh();}catch(e){setError(messageOf(e));}finally{setBusy(false);}
 }
 if(!eligible&&!history.length)return null;
 return <section className="settings-group" aria-label="固定候选任务交接">
  <h3>固定候选交接 / 接续开发</h3>
  {history.map(h=><p key={h.id}>{time(h.at)} · {nodeLabel(h.from_node_id)} → {nodeLabel(h.to_node_id)} · {short(h.commit)} · {h.reason}</p>)}
  {reconfirmable&&<ReconfirmHandoff key={latest.id+':'+task.version} task={task} handoff={latest} client={client} refresh={refresh} stale={stale}/>}
  {eligible&&candidate&&source&&<><p>原执行主机：{nodeLabel(source.node_id)}；原候选 {short(candidate.commit)} · 基线 {short(candidate.main)}</p>
    <p>修复额度 {task.repairs}/{task.max_repairs}，重试额度 {task.retries}/{task.max_retries}，原授权范围：</p><ul>{task.allowed_paths?.map(path=><li key={path}><code>{path}</code></li>)}</ul>
    <p>原审查：{candidate.review?.summary||'尚无审查结论'}</p>
    {candidate.review?.findings?.length?<ul>{candidate.review.findings.map((f,i)=><li key={i}>{f}</li>)}</ul>:null}
    <p>剩余工作以原需求、验收与审查意见为准；已记录检查 {candidate.checks?.length??0} 项。新节点须重新验证。</p>
    <label>更换开发节点<select value={target} disabled={busy||stale} onChange={e=>setTarget(e.target.value)}><option value="">请选择已支持固定交接的目标主机</option>{nodes.map(n=><option key={n.id} value={n.id}>{nodeLabel(n.id)}</option>)}</select></label>
    <label>交接原因<textarea value={reason} onChange={e=>setReason(e.target.value)} disabled={busy||stale}/></label>
    {exhausted&&<label><input type="checkbox" checked={extra} onChange={e=>setExtra(e.target.checked)}/> 明确追加一次有限修复授权（保留已消耗次数）</label>}
    <div className="actions"><button className="secondary" disabled={busy||stale} onClick={()=>void inspect()}>核对固定代码与当前主干</button><button className="primary" disabled={!verified||!target||!reason.trim()||exhausted!==extra||busy||stale} onClick={()=>void handoff()}>交接并继续修复</button></div>
    {preview&&<><p>当前主干 {short(preview.current_main)} · 候选原基线 {short(preview.candidate_main)}</p>{preview.current_main!==preview.candidate_main&&<><p className="hold">主干已变化。确认后，原候选仍是新节点首次工作区，后续按新主干重新验证，不继承原批准。</p><label><input type="checkbox" checked={confirmedMain===preview.current_main} onChange={e=>setConfirmedMain(e.target.checked?preview.current_main:"")} />明确确认当前主干 {short(preview.current_main)}</label></>}<details open><summary>已完成代码涉及 {(preview.paths??[]).length} 个路径</summary><ul>{(preview.paths??[]).map(p=><li key={p}><code>{p}</code></li>)}</ul></details></>}
  </>}
  {error&&<p role="alert">{error}</p>}{notice&&<p role="status">{notice}</p>}
 </section>;
}


function ReconfirmHandoff({task,handoff,client,refresh,stale}:{task:Task;handoff:NonNullable<Snapshot['fixed_candidate_handoffs']>[number];client:ApiClient;refresh:()=>void;stale:boolean}){
 const [preview,setPreview]=useState<FixedHandoffPreview>(),[reason,setReason]=useState(''),[approved,setApproved]=useState(false),[busy,setBusy]=useState(false),[error,setError]=useState('');
 const request:FixedHandoffReconfirmRequest={expected_version:task.version,handoff_id:handoff.id};
 async function read(){setBusy(true);setError('');setApproved(false);setPreview(undefined);try{setPreview(await client.query<FixedHandoffPreview>(`/tasks/${encodeURIComponent(task.id)}/fixed-handoff-reconfirm-preview`,request));}catch(e){setError(messageOf(e));}finally{setBusy(false);}}
 async function apply(){if(!preview||!approved||!reason.trim()||busy||stale||preview.task_version!==task.version||preview.commit!==handoff.commit)return;setBusy(true);setError('');try{await client.write<Task>(`/tasks/${encodeURIComponent(task.id)}/fixed-handoff-reconfirm`,{...request,expected_current_main:preview.current_main,reason:reason.trim()});refresh();}catch(e){setError(messageOf(e));}finally{setBusy(false);}}
 return <section aria-label="重新核对已交接任务"><p>若交接确认后主干又发生变化，可再次核对原固定候选，不增加修复次数、不更换节点。</p><button className="secondary" disabled={busy||stale} onClick={()=>void read()}>重新核对交接主干</button>
 {preview&&<><p>原确认 {short(handoff.confirmed_main??handoff.main)} · 当前 {short(preview.current_main)} · 固定代码 {short(preview.commit)}</p><label>重新确认原因<textarea value={reason} onChange={e=>setReason(e.target.value)}/></label><label><input type="checkbox" checked={approved} onChange={e=>setApproved(e.target.checked)}/> 明确确认当前主干，仍使用原固定代码</label><button className="primary" disabled={!approved||!reason.trim()||busy||stale} onClick={()=>void apply()}>保存本次确认，不增加额度</button></>}
 {error&&<p role="alert">{error}</p>}</section>;
}
