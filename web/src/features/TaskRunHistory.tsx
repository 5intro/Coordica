import { RunDeliveryOutcome } from './DeliveryOutcome';
import type { Event, Run, Snapshot, Task } from '../api.generated';
import { roleLabel, Status, time } from '../components/ui';
import { awaitingFirstClaim, completedTask, firstClaimLabel, runDetailState } from './taskState';

type Props = { run: Run; events: readonly Event[]; nodeName: string };

function ImplementationClaim({ run, events, nodeName }: Props) {
  const records = events.filter((e) => e.kind === 'run.claimed' && e.object_id === run.id);
  const claim = records.length === 1 ? records[0] : undefined;
  if (!claim || !run.node_id || claim.actor !== run.node_id) {
    return <small>Run 建立于 {time(run.started_at)} · {nodeName}。当前快照缺少可核对的领取记录。</small>;
  }

  let reason = '领取方式未识别';
  if (claim.detail === 'implement:codex; reason=owner_selected_runner' && run.tool === 'codex') {
    reason = 'Owner 指定节点';
  } else if (claim.detail === `implement:${run.tool}`) {
    reason = '普通领取，未记录节点间的排序理由';
  }

  // The Center sends the most recent audit events first. Only the first
  // generation can measure approval to first claim, including any holds.
  const approval = run.generation === 1
    ? events.find((e) => e.kind === 'task.approve' && e.object_id === run.task_id && e.sequence < claim.sequence)
    : undefined;
  const elapsedMs = approval ? Date.parse(claim.time) - Date.parse(approval.time) : NaN;
  return <div role="group" aria-label="实现领取记录">
    <small>{nodeName} 已领取 · {reason} · 第 {run.generation} 代</small>
    <small>中心记录领取 <time dateTime={claim.time} title={claim.time}>{time(claim.time)}</time>
      {approval && elapsedMs > 0 && <> · 批准至首次领取{elapsedMs < 100 ? '不足 0.1 秒' : `约 ${(elapsedMs / 1000).toFixed(1)} 秒`}
        （批准于 <time dateTime={approval.time} title={approval.time}>{time(approval.time)}</time>）</>}
    </small>
  </div>;
}

type HistoryProps = { task: Task; runs: readonly Run[]; snapshot: Snapshot; approvedAfterGoalChange: boolean };

function EmptyHistory({ task, snapshot, approvedAfterGoalChange }: Omit<HistoryProps, 'runs'>) {
  if (completedTask(task.state)) return '任务已完成，快照未提供运行历史。';
  if (approvedAfterGoalChange) return '尚无运行。';
  if (task.state === 'draft') return '尚无运行，等待批准。';
  if (awaitingFirstClaim(task)) {
    const approval = snapshot.events?.find((e) => e.kind === 'task.approve' && e.object_id === task.id);
    return <>{firstClaimLabel(task, snapshot.nodes)}。
      {approval && <>中心记录批准 <time dateTime={approval.time} title={approval.time}>{time(approval.time)}</time></>}
    </>;
  }
  return '当前快照无运行记录。';
}

export function TaskRunHistory({ task, runs, snapshot, approvedAfterGoalChange }: HistoryProps) {
  return <section className="detail-section">
    <h3>执行历史 <span className="count">{runs.length}</span></h3>
    {runs.length ? <div className="rows">{runs.map((run) => <div className="data-row" key={run.id}>
      <div>
        <strong>{roleLabel(run.kind)} · {run.tool}</strong>
        {run.kind === 'implement'
          ? <ImplementationClaim run={run} events={snapshot.events ?? []}
            nodeName={snapshot.nodes?.find((node) => node.id === run.node_id)?.name || run.node_id} />
          : <small>{time(run.started_at)}</small>}
        {run.detail && <small>{run.detail}</small>}
        <RunDeliveryOutcome run={run}/>
        <a href={`#runs?id=${encodeURIComponent(run.id)}`}>查看{roleLabel(run.kind)} Run</a>
      </div>
      <Status value={runDetailState(run)} />
    </div>)}</div> : <p className="muted"><EmptyHistory task={task} snapshot={snapshot} approvedAfterGoalChange={approvedAfterGoalChange} /></p>}
  </section>;
}
