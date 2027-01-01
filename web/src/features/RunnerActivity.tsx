import { RunDeliveryOutcome, runDeliveryLabel } from './DeliveryOutcome';
import type { NodeSnapshot, Run } from '../api.generated';
import { Glass } from '../components/material/Glass';
import { Icon } from '../components/material/icons';
import { duration, platformLabel, runStatus, Status, time } from '../components/ui';
import { currentWork } from './management';
import { executionFailureHint, observedRunState } from './taskState';
import { boundQueue, needsStopReceipt, runnerTaskStatus } from './runnerState';

const stages: Record<string, string> = { implement: '实现', review: '独立评审', repair: '修复', verification: '验证' };
type Props = { snapshot: NodeSnapshot; stale: boolean };

function runEvidence(run: Run, stale: boolean) {
  if (stale && currentWork(run)) return { value: 'execution_unknown', label: '上次记录 · 状态待核对' };
  const value = observedRunState(run);
  if (value === 'lost') return { value, label: run.quiescent ? '失联' : '失联 · 未确认停止' };
  if (value === 'cancel_requested' && run.quiescent) return { value, label: '已请求停止' };
  return { value, label: runStatus(value) };
}

function NodeBrief({ snapshot, stale, active }: Props & { active: Run[] }) {
  const node = snapshot.node;
  const unresolved = active.filter(needsStopReceipt);
  const observed = active.filter((r) => observedRunState(r) === 'running');
  const headline = stale ? '上次快照 · 状态待核对'
    : unresolved.length ? `${unresolved.length} 项尚未确认静止`
    : !active.length && !snapshot.project_name ? '等待中心登记项目'
    : !active.length && !node.capabilities?.some(tool => tool.available) ? '待核对本机工具'
    : !active.length ? '中心暂无进行中的执行记录'
    : active.length === 1 ? runEvidence(active[0], false).label
    : `${observed.length} 项已上报活动，${active.length - observed.length} 项待核对`;
  const hint = stale ? '恢复连接后刷新，核对原运行记录。'
    : unresolved.length ? '保留原节点和数据目录，与 Owner 核对原 Run 的停止回执。'
    : active.length ? [...new Set(active.map(r => r.tool + ' · ' + (stages[r.kind] || r.kind)))].join('　/　')
    : node.revoked ? '节点已撤销，请联系 Owner 核对配对状态。'
    : node.draining || node.disabled_new_work ? '节点已暂停接收新任务。'
    : !snapshot.project_name ? '等待 Owner 在中心登记项目。'
    : snapshot.project_paused ? '新的执行等待 Owner 恢复项目。'
    : !node.capabilities?.some(tool => tool.available) ? '请在 Agent 管理中检查安装与探测记录。'
    : '本机领取任务后，可在下方核对执行和交付记录。';
  return <section className="overview-brief runner-brief">
    <div className="overview-brief-main">
      <div className="overview-brief-body">
        <div className="overview-brief-title"><Icon name="activity" size={18} /><h2>本机 Agent 在做什么</h2></div>
        <p className="overview-objective">{headline}</p>
        <div className="overview-brief-links"><span>{hint}</span></div>
      </div>
      <div className="overview-completion"><strong>{node.capacity ?? '—'}</strong>并发容量</div>
    </div>
    <div className="overview-receipt">
      <span><Icon name="code" size={15} />{platformLabel(node.platform)}</span>
      <time>最后上报 {time(node.last_seen)}</time>
    </div>
  </section>;
}

function ExecutionRow({ run, title, stale }: { run: Run; title: string; stale: boolean }) {
  const evidence = runEvidence(run, stale);
  return <Glass className="work-card" radius={14} refract={false}>
    <details className="runner-execution">
      <summary>
        <span className="runner-execution-title"><strong>{title}</strong>
          {executionFailureHint(run) && <small className="hold">{executionFailureHint(run)}</small>}
          <small>{run.tool} · {stages[run.kind] ?? run.kind} · 领取于 {time(run.started_at)}</small>
        </span>
        <span className="runner-run-facts">
          <Status {...evidence} />
          {runDeliveryLabel(run) && <small>{runDeliveryLabel(run)}</small>}
          <span className={`status ${run.quiescent ? 'green' : 'neutral'}`}>{run.quiescent ? '已确认静止' : '未确认静止'}</span>
        </span>
        <span>已计入 {duration(run.elapsed_seconds)}</span>
        <span className="runner-more">技术详情 <Icon name="chevron" size={14} /></span>
      </summary>
      <div className="runner-evidence">
        <code>{run.id}</code>
        {(run.model || run.reasoning_effort) && <small>本次执行参数 · {run.model || '模型未记录'} · {run.reasoning_effort || '强度未记录'}</small>}
        <RunDeliveryOutcome run={run} stale={stale}/>
        <p>{run.detail || '中心尚无补充记录。'}</p>
        <p>中心发放 {time(run.started_at)}{run.finished_at ? ` · 中心收尾记录 ${time(run.finished_at)}` : ''}
          {run.grant_seconds > 0 && ` · 授予 ${duration(run.grant_seconds)}`} · 租约截止 {time(run.lease_until)}</p>
        <code>B {run.base || '未记录'}<br />H {run.head || '未记录'}</code>
      </div>
    </details>
  </Glass>;
}

type ActivityProps = Props & { showAll?: () => void; openTask?: (id: string) => void; taskID?: string; showHistory?: () => void };

export function RunnerActivity({ snapshot, stale, showAll, openTask, taskID, showHistory }: ActivityProps) {
  // NodeSnapshot returns the Center ledger in creation order.
  const runs = (snapshot.runs ?? []).filter(run => !taskID || taskID === run.task_id).reverse();
  const queue = showAll ? boundQueue(snapshot) : [];
  // Never hide a missing stop receipt behind more recent completed work.
  const active = runs.filter(r => !r.quiescent);
  const recent = runs.filter(r => r.quiescent);
  const visible = showAll ? [...active, ...recent.slice(0, 3)] : runs;
  const titles = new Map(snapshot.tasks?.map(t => [t.id, t.title]));
  return <div className="runner-activity">
    {showAll && <NodeBrief snapshot={snapshot} stale={stale} active={active} />}
    {queue.length > 0 && openTask && <section className="runner-queue overview-hosts" aria-label="本机待领取任务">
      <header><h2><Icon name="task" size={18} />{stale ? '上次绑定记录' : '本机已绑定 · 尚未领取'} <span>{queue.length}</span></h2>
        <button className="text-button" onClick={() => openTask(queue[0].id)}>查看任务池 →</button></header>
      {queue.slice(0, 2).map(task => <button key={task.id} className="runner-queue-item" onClick={() => openTask(task.id)}>
        <strong>{task.title}</strong><span>{runnerTaskStatus(task, snapshot, stale)}</span><Icon name="chevron" size={14} />
      </button>)}
    </section>}
    <section className="run-history">
      <header className="overview-todo-heading">
        <h2><Icon name="clock" size={18} />中心记录的本机执行 <span className="count">{runs.length}</span></h2>
        {showAll && <button className="text-button" onClick={showAll}>全部记录 →</button>}
        {taskID && <button className="text-button" onClick={showHistory}>查看所有任务的执行记录 →</button>}
      </header>
      <div className="overview-pool">
        {visible.length ? <ul>{visible.map(run => <li key={run.id}>
          <ExecutionRow run={run} title={titles.get(run.task_id) ?? '未命名任务'} stale={stale} />
        </li>)}</ul> : <div className="overview-pool-empty">
          <Icon name="task" size={21} /><span>{stale ? '上次快照没有运行记录' : '本机尚无实际运行'}</span>
          <small>{queue.length ? '任务领取后，执行记录会显示在这里。' : '这里只显示分配到这台电脑的任务。'}</small>
        </div>}
      </div>
      {runs.length > 0 && <details className="run-detail"><summary>如何核对完成回执</summary>
        <p>在任务的“技术详情”中取得 Run ID，再到本机 Runner 的启动终端查看同一 ID 最新的交付记录。
          <code>handoff.pending</code> 表示回执仍待确认，保留原数据目录并让 Runner 继续交付。
          <code>handoff.acknowledged</code> 表示本机已收到中心应答。需要核对候选时，请 Owner 打开原任务。</p>
      </details>}
    </section>
  </div>;
}
