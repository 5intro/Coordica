import type { DispatchAssessment, NodeDispatchDiagnostics } from '../api.generated';

export function DispatchHostStatus({ status, stale, owner }: {status?: NodeDispatchDiagnostics; stale?: boolean; owner?: boolean}) {
  if (!status) return <p className="muted">当前版本未提供实际领取门禁诊断，请核对 Center 版本及节点上报。</p>;
  if (stale) return <p className="muted">领取诊断暂未更新，不能据上次结果判断本机可领取。</p>;
  const stages = [status.claim_stage, status.approval_stage, ...(status.planning_stage ?? [])];
  return <section className="panel dispatch-diagnostics" aria-label="领取与自动推进诊断">
    <h3>本节点当前可领取预检：{status.implementable + status.reviewable} 项</h3>
    <p className="muted">开发 {status.implementable} · 审查 {status.reviewable}。不是已领取的任务；实际领取时仍需核对最新授权与仓库。</p>
    <ol>{stages.map((item, i) => <li key={i}><strong>{item.kind === 'claim' ? '自动领取已有任务' : item.kind === 'approval' ? '合法提案自动审批' : '持续规划下一项任务'}</strong>：{item.reason}<p>{item.next_step}</p></li>)}</ol>
    {!!status.reasons?.length && <details><summary>当前等待原因与影响</summary><ul>{(status.reasons ?? []).map(row=><li key={row.code}>{row.reason} · {row.count} 项<p>{row.next_step}</p></li>)}</ul></details>}
    {owner && <nav className="actions"><a href="#tasks">任务池</a><a href="#settings">自动化与项目设置</a><a href="#leader">目标及持续规划</a></nav>}
  </section>;
}

export function dispatchTaskHeadline(assessments?: DispatchAssessment[] | null) {
  if (!assessments?.length) return undefined;
  const ready = assessments.find(a => a.code === 'eligible');
  if (ready) return '领取门禁预检通过';
  const relevant = assessments.find(a => a.code !== 'other_node') ?? assessments[0];
  return relevant?.reason;
}

export function DispatchTaskStatus({ assessments, stale, names, raw, owner }: {
  assessments?: DispatchAssessment[] | null; stale?: boolean; names?: Record<string,string>; raw: string; owner?: boolean;
}) {
  if (!assessments?.length) return null;
  if (stale) return <p className="muted">领取诊断暂未更新，不据旧结果处理任务。</p>;
  return <section aria-label="任务领取门禁诊断" className="dispatch-task-status">
    <h3>{dispatchTaskHeadline(assessments)}</h3>
    <details open={assessments.length===1}><summary>影响节点与下一步</summary>
      <ul>{assessments.map(a => <li key={a.node_id}>{names?.[a.node_id] ?? (owner ? (a.node_id || '未绑定主机') : '本机')} · {a.reason}<p>{a.next_step}</p></li>)}</ul>
    </details>
    <details><summary>技术详情：原始任务状态</summary><code>{raw}</code></details>
    {owner && <div className="actions"><a href="#agents">查看节点执行环境</a><a href="#leader">核对目标/持续规划</a></div>}
  </section>;
}
