import type { Candidate, Snapshot, Task } from '../../api.generated';
import { ApiClient } from '../../api/client';
import { Feedback } from '../../components/ui';
import { useAction } from '../../hooks/useAction';

export function ReviewEvidenceRecovery({candidate,snapshot,client,refresh}:{candidate:Candidate;snapshot:Snapshot;client:ApiClient;refresh:()=>void}){
 const action=useAction(refresh);
 const task=snapshot.tasks?.find(t=>t.id===candidate.task_id);
 const review=candidate.review;
 if(!task||candidate.state!=='rejected'||candidate.id!==task.current_candidate_id||review?.verdict!=='blocked'||review.findings?.length||review.issues?.length||
    review.recovery&&review.recovery.category!=='evidence_missing')return null;
 const run=snapshot.runs?.find(r=>r.id===review.run_id);
 const stopped=!!run&&run.kind==='review'&&run.state==='succeeded'&&run.quiescent&&!!run.finished_at&&run.base===candidate.commit&&run.generation===task.generation&&
   !run.detail.startsWith('review blocked before agent execution: ')&&!task.current_run_id&&task.authorization_version===candidate.authorization_version;
 const exhausted=task.retries>=task.max_retries;
 const allowed=stopped&&!exhausted&&['human_decision','paused','failure_assessment'].includes(task.hold_reason);
 return <section className="detail-section" aria-label="固定候选证据复审"><h3>固定候选证据复审</h3>
 <p>{review.recovery?.reason||'旧版本审查未单独标记证据缺口；请核实确无实际代码缺陷，重审不等于批准。'}</p>
 <p>候选不变；补取 Center 已保存的检查与停止回执，必要时重验。仅消耗既有复审重试额度，不重新开发，不自动批准或合并。</p>
 <p>剩余重试 {Math.max(0,task.max_retries-task.retries)} 次。{exhausted?'额度已耗尽，请在任务详情核对原记录与授权。':!stopped?'原独立审查停止或版本证据不完整，请核对原运行。':''}</p>
 {run&&<a href={'#runs?id='+encodeURIComponent(run.id)}>查看原独立审查 →</a>}
 <button className="secondary" disabled={!allowed||action.busy} onClick={()=>{if(!run||!window.confirm('确认已核对证据缺失而非代码缺陷？保留原候选、旧审查、范围及预算；请求复审后仍需明确恢复任务。'))return;
 void action.execute(()=>client.write<Task>('/tasks/'+encodeURIComponent(task.id)+'/retry-review-evidence',{expected_version:task.version,expected_candidate_id:candidate.id,expected_candidate_version:candidate.version,expected_commit:candidate.commit,review_run_id:run.id,reason:'Owner confirmed missing external review evidence; retry original fixed candidate.'}),'已登记同候选证据复审，请核对中心状态并恢复任务。');}}>补取证据并复审原候选</button><Feedback {...action}/></section>;
}
