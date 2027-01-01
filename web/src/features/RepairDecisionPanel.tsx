import { useState } from 'react';
import type { Snapshot, Task } from '../api.generated';
import type { Page } from '../App';
import { ApiClient } from '../api/client';
import { Feedback, short, stateLabel } from '../components/ui';
import { useAction } from '../hooks/useAction';
import { BudgetEditor } from './Recovery';
import { repairDecisionCurrent, repairReasonLabel, repairOptionAvailable, repairResumeAvailable, repairResumeRequest, type RepairDecisionProjection } from './repairDecisionModel';

type Props = {
  task: Task; decision: RepairDecisionProjection; snapshot: Snapshot;
  client: ApiClient; refresh: () => void; navigate: (page: Page, id?: string) => void; stale?: boolean;
};

// This is a focused Owner decision, not a second task or handoff editor.
// Mutations reuse the existing versioned budget and resume gates.
export function RepairDecisionPanel({ task, decision: p, snapshot, client, refresh, navigate, stale = false }: Props) {
  const action = useAction(refresh);
  const [budgetDraft, setBudgetDraft] = useState<{task:Task; signature:string}>();
  const [submitted, setSubmitted] = useState('');
  const [retained, setRetained] = useState('');
  const current = !stale && repairDecisionCurrent(snapshot, task, p);
  const signature = JSON.stringify([p.task_id,p.task_version,p.authorization_version,p.candidate_id,p.candidate_version,p.candidate_commit,p.review_run_id,p.target_node_id]);
  const nodeLabel = (id?: string) => id ? (snapshot.nodes?.find(n=>n.id===id)?.name ?? id) : '未核验';
  const candidateLabel = p.candidate_commit ? short(p.candidate_commit) : '暂无固定候选';
  const canResume = repairResumeAvailable(snapshot,task,p,stale) && submitted !== signature;
  const candidate = snapshot.candidates?.find(c=>c.id===p.candidate_id && c.task_id===task.id);
  const canEditBudget = current && p.authorization_current && p.stop_confirmed && !task.current_run_id
    && task.reserved_seconds === 0 && repairOptionAvailable(p,'edit_budget')
    && (!p.candidate_id || Boolean(candidate && candidate.authorization_version===task.authorization_version
       && snapshot.runs?.some(r=>r.id===p.source_run_id && r.task_id===task.id && r.quiescent && r.finished_at)
       && (!p.review_run_id || snapshot.runs?.some(r=>r.id===p.review_run_id && r.task_id===task.id && r.quiescent && r.finished_at))))
    && !(snapshot.runs??[]).some(r=>r.task_id===task.id&&!r.quiescent) && ['repair_limit_zero','repair_budget_exhausted','time_budget_exhausted'].includes(p.reason);
  const canRenderBudget = canEditBudget && budgetDraft?.signature === signature && budgetDraft.task.version === task.version;
  async function resume() {
    if (!canResume) return;
    if (!window.confirm('仅恢复当前固定候选在原主机的下一轮返修？此次使用一次已获授权的修复额度，仍须等待领取及重新验证、审查，不扩大授权。')) return;
    if (await action.execute(() => client.write<Task>(`/tasks/${encodeURIComponent(task.id)}/resume`, repairResumeRequest(task, p)),
      '已请求原机返修，等待原主机领取；请以中心记录为准。未批准或合并候选。')) {
      setSubmitted(signature);
    }
  }

  function inspect(action: string) {
    switch(action) {
      case 'inspect_candidate': if (p.candidate_id) navigate('candidates',p.candidate_id); break;
      case 'inspect_task': navigate('tasks',task.id); break;
      case 'inspect_run': if (p.review_run_id || p.source_run_id) navigate('runs',p.review_run_id || p.source_run_id); break;
      case 'inspect_agent': if (p.target_node_id || p.source_node_id) navigate('agents',p.target_node_id || p.source_node_id); break;
    }
  }

  return <section aria-label="原机返修决策" className="detail-section">
    <h3>需要您决定什么</h3>
    <p>{p.question || repairReasonLabel(p.reason)}</p>
    <h3>为什么需要人工决策</h3>
    <p>{repairReasonLabel(p.reason)}：{p.message}</p>
    {!current && <p className="hold" role="status">当前快照已过期，或候选、授权、预算版本已变化。先刷新并重新核对，不提交原返修操作。</p>}
    <dl className="facts">
      <dt>原固定候选</dt><dd>{p.candidate_id ? <button className="text-button" title={p.candidate_commit} onClick={()=>navigate('candidates',p.candidate_id)}>{candidateLabel} · v{p.candidate_version} →</button> : candidateLabel}</dd>
      <dt>当前授权</dt><dd>授权 v{task.authorization_version} · {p.authorization_current && current ? '与原候选一致' : '待核对'} · 契约 v{task.version}</dd>
      <dt>原机 / 主责节点</dt><dd>{nodeLabel(p.source_node_id)} / {nodeLabel(p.target_node_id)}</dd>
      <dt>修复次数</dt><dd>已用 {p.repairs_used} / 上限 {p.max_repairs}，剩余 {p.remaining_repairs}</dd>
      <dt>停止证据</dt><dd>{p.stop_confirmed && current ? '原执行已确认停止' : '未能核验当前停止证据'}</dd>
      <dt>审查结论</dt><dd>{p.review_verdict ? stateLabel(p.review_verdict) : '待核对'}{p.review_run_id && <> · <button className="text-button" onClick={()=>navigate('runs',p.review_run_id)}>查看原审查 Run →</button></>}</dd>
    </dl>
    {p.review_run_id && <p className="muted">审查 Run 结束成功仅代表提交了审查回执，不代表候选通过或已集成。</p>}
    {p.recommendation && <><h3>建议</h3><p>{p.options?.find(o=>o.action===p.recommendation)?.label || p.recommendation}</p></>}
    <h3>可选方案及影响</h3>
    {p.options?.map(o=>{
      const known = ['resume','edit_budget','preserve_paused','inspect_candidate','inspect_task','inspect_run','inspect_agent'].includes(o.action);
      const disabled = !known || !o.available || action.busy || (o.action==='resume' && !canResume) || (o.action==='edit_budget' && !canEditBudget)
        || (o.action==='inspect_candidate' && !p.candidate_id) || (o.action==='inspect_run' && !(p.review_run_id||p.source_run_id))
        || (o.action==='inspect_agent' && !(p.target_node_id||p.source_node_id));
      return <div className="form-stack" key={o.action}>
        <button type="button" className={o.action==='resume'?'primary':'secondary'} disabled={disabled}
          aria-expanded={o.action==='edit_budget'?Boolean(canRenderBudget):undefined}
          onClick={()=>{
            if(o.action==='resume') void resume();
            else if(o.action==='edit_budget') setBudgetDraft(canRenderBudget?undefined:{task:{...task},signature});
            else if(o.action==='preserve_paused') setRetained(signature);
            else inspect(o.action);
          }}>{o.label}</button>
        <p className="muted">{o.impact}</p>
      </div>;
    })}
    {retained === signature && <p role="status">未提交变更；保持原有暂停或阻断和已批准授权。</p>}
    {budgetDraft && !canRenderBudget && <p role="status">预算表单所依据的任务已变化，请重新打开预算调整。</p>}
    {canRenderBudget && <><p className="hold">调整有限额度仅修改预算，不会自动恢复。成功后请刷新并核对当前候选，再明确选择恢复原机返修。</p>
      <BudgetEditor task={budgetDraft!.task} client={client} refresh={refresh} onClose={()=>setBudgetDraft(undefined)} /></>}
    <Feedback {...action}/>
    <p><button className="text-button" onClick={()=>navigate('tasks',task.id)}>查看原任务、验收与运行记录 →</button></p>
  </section>;
}
