import type { LeaderExecution, Snapshot } from '../../api.generated';
import { leaderBusiness, type LeaderBusinessObjectKind } from '../../api/leaderActivity';
import { Status, short, time } from '../../components/ui';

const objectLabel: Record<LeaderBusinessObjectKind, string> = {
  requirement: '需求', requirement_change: '需求变更', scope_request: '范围申请', task: '任务',
  failure_assessment: '失败评估', document_proposal: '文档提案', decision: '决策', conversation: '咨询',
};

type Reference = { label: string; href?: string };

function relatedObject(snapshot: Snapshot | undefined, kind: LeaderBusinessObjectKind, id: string): Reference {
  const fallback = { label: objectLabel[kind] + ' · ' + short(id, 16) };
  if (!snapshot) return fallback;
  const link = (page: string, target: string, label: string): Reference =>
    ({ label, href: '#' + page + '?id=' + encodeURIComponent(target) });
  if (kind === 'requirement') {
    const item = snapshot.requirements?.find(value => value.id === id);
    return item ? link('requirements', item.id, item.title) : fallback;
  }
  if (kind === 'task') {
    const item = snapshot.tasks?.find(value => value.id === id);
    return item ? link('tasks', item.id, item.title) : fallback;
  }
  if (kind === 'scope_request') {
    const request = snapshot.scope_requests?.find(value => value.id === id);
    const task = snapshot.tasks?.find(value => value.id === request?.task_id);
    return task ? link('tasks', task.id, '范围申请 · ' + task.title) : fallback;
  }
  if (kind === 'decision') {
    const item = snapshot.decisions?.find(value => value.id === id);
    if (!item) return fallback;
    const active = ['pending', 'open'].includes(item.status);
    return { ...link('blocks', 'decision:' + item.id, '决策 · ' + short(item.id, 16)),
      href: '#blocks?id=' + encodeURIComponent('decision:' + item.id) + (active ? '' : '&history=history') };
  }
  if (kind === 'conversation') {
    const item = snapshot.conversations?.find(value => value.id === id);
    const run = snapshot.planning_runs?.find(value => value.id === item?.run_id);
    return run ? link('planning', run.id, '咨询记录 · ' + short(id, 16)) : fallback;
  }
  // The current project snapshot does not include every record type. Do
  // not guess an object title, link to a different record, or fetch raw data.
  return fallback;
}

function fallbackSummary(execution: LeaderExecution): string {
  switch (execution.state) {
    case 'queued': return '中心已排队，等待执行；暂无已核实业务产出。';
    case 'running': return 'Leader 正在处理；中心尚无已核实业务产出。';
    case 'pending_result': return '执行结果等待中心核对，不能视为业务完成或授权。';
    case 'cancel_requested': return '已请求取消，等待原执行停止；暂无可核实的新增成果。';
    case 'unknown_live': case 'lost': return '原执行停止尚未确认，不应推断任务完成或重新派发。';
    case 'failed': case 'cancelled': case 'stopped': return '中心记录本次执行未完成；请核对原任务或决策。';
    case 'history_only': case 'history_unavailable': return '历史记录缺少可核实的业务状态，不用后续执行推断当时结果。';
    default: return '中心已记录执行状态，尚未提供此执行的业务结果摘要。';
  }
}

export function LeaderBusinessProgress({ execution, title, snapshot, queriedAt, connected }: {
  execution?: LeaderExecution;
  title?: string;
  snapshot?: Snapshot;
  queriedAt?: string;
  connected: boolean;
}) {
  if (!execution) return <div className="leader-business-empty"><h3>暂无业务执行</h3>
    <p className="muted">Leader 开始处理已授权的目标、需求或咨询后，中心确认的进展会显示在这里。</p>
  </div>;
  const business = leaderBusiness(execution);
  const facts = business?.facts ?? [];
  const historical = ['history_only', 'history_unavailable'].includes(execution.state);
  return <section className="leader-business-card" aria-labelledby="leader-business-heading">
    <div className="leader-business-heading">
      <div><span className="leader-business-eyebrow">当前所选执行</span><h3 id="leader-business-heading">{title}</h3></div>
      <Status value={execution.state} />
    </div>
    <p className="leader-business-summary" aria-live="polite">{business?.summary ?? fallbackSummary(execution)}</p>
    {!historical && facts.length > 0 && <ul className="leader-business-facts" aria-label="中心业务事实">
      {facts.map((fact, index) => <li key={fact.kind + ':' + index} className="leader-fact">
        <div className="leader-fact-heading"><span>{fact.label}</span>{fact.count !== undefined &&
          <strong className="leader-fact-count">{fact.count.toLocaleString('zh-CN')}</strong>}</div>
        {fact.object_kind && (fact.object_ids?.length ?? 0) > 0 && <div className="leader-fact-references">
          <span className="muted">关联对象（当前快照）</span>
          {fact.object_ids!.map(id => {
            const ref = relatedObject(snapshot, fact.object_kind!, id);
            return ref.href ? <a className="leader-fact-reference" key={id} href={ref.href}>{ref.label} <span aria-hidden="true">↗</span></a>
              : <span className="leader-fact-reference muted" key={id} title={id}>{ref.label}</span>;
          })}
        </div>}
      </li>)}
    </ul>}
    {!business && !historical && <p className="leader-business-note">此中心尚未提供业务事实，工具调用不计入业务成果。</p>}
    {business && !facts.length && !historical && <p className="leader-business-note">中心目前没有可核对的新增业务事实；不以日志条数或运行时长计算完成度。</p>}
    <div className="leader-business-meta">
      <span>{execution.tree_stopped ? '中心已确认停止' : '尚无停止确认'}</span>
      <span>{execution.settled ? '已结算' : '未结算'}</span>
      <span>{connected ? '核对于' : '最后核对于'} {time(queriedAt)}</span>
    </div>
  </section>;
}
