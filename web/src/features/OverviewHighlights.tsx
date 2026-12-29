import { useId, useLayoutEffect, useRef, useState } from 'react';
import type { Event, Snapshot } from '../api.generated';
import { Icon } from '../components/material/icons';
import { roleLabel, stateLabel, time } from '../components/ui';
import { confirmedInitialization } from './initialization/useInitializationConfirmation';
import { completedTask } from './taskState';

type Props = { snapshot: Snapshot; stale: boolean };

function Completion({ tasks }: Pick<Snapshot, 'tasks'>) {
  const counted = tasks?.filter((task) => task.state !== 'cancelled') ?? [];
  if (!counted.length) {
    return <div className="overview-start">
      <Icon name="task" size={23} />
      <span>{tasks?.length ? '任务均已取消' : '暂无任务记录'}</span>
      <a href="#tasks">打开任务池 <Icon name="arrow" size={14} /></a>
    </div>;
  }
  const completed = counted.filter((task) => completedTask(task.state)).length;
  const percent = Math.floor(100 * completed / counted.length);
  return <div className="overview-completion">
    <div className="overview-meter" role="meter" aria-label="任务完成度" aria-valuemin={0}
      aria-valuenow={completed} aria-valuemax={counted.length} aria-valuetext={`已完成 ${completed} 项，共 ${counted.length} 项，不含已取消`}>
      <svg viewBox="0 0 100 100" aria-hidden="true">
        <circle cx="50" cy="50" r="44" />
        {completed > 0 && <circle cx="50" cy="50" r="44" pathLength={counted.length}
          strokeDasharray={`${completed} ${counted.length}`} transform="rotate(-90 50 50)" />}
      </svg>
      <strong>{percent}<small>%</small></strong>
    </div>
    <span>{completed}/{counted.length} 已完成</span>
  </div>;
}

export function ProjectBrief({ snapshot, stale }: Props) {
  const [expanded, setExpanded] = useState(false);
  const id = useId();
  const text = useRef<HTMLParagraphElement>(null);
  const [clipped, setClipped] = useState(true);
  const goal = snapshot.planning_document?.objective?.trim();
  const approved = confirmedInitialization(snapshot.initialization);
  const summary = goal || approved?.baseline.requirements;
  const subject = !goal && summary ? '已确认约定 · 需求' : '项目目标';
  useLayoutEffect(() => {
    const element = text.current;
    if (!element || expanded || typeof ResizeObserver === 'undefined') return;
    const measure = () => setClipped(element.scrollHeight > element.clientHeight);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, [expanded, summary]);

  return <section className="overview-brief" aria-label="项目进度">
    <div className="overview-brief-main">
      <div className="overview-brief-body">
        <div className="overview-brief-title">
          <Icon name="activity" size={18} />
          <h2>{stale && '上次快照 · '}{subject}</h2>
          {summary && (clipped || expanded) && <button type="button" aria-expanded={expanded} aria-controls={id}
            onClick={() => setExpanded(!expanded)}>{expanded ? '收起' : '展开'}{goal ? '目标' : '全文'}</button>}
        </div>
        <p ref={text} id={id} className="overview-objective" data-expanded={expanded}>{summary || '尚未记录目标'}</p>
        <div className="overview-brief-links">
          <a href="#documents"><Icon name="document" size={16} />项目文档
            {approved && <span>{stale ? '上次确认' : '确认版'} v{approved.version}</span>}
          </a>
          <a href="#testing"><Icon name="test" size={16} />测试概况</a>
        </div>
      </div>
      <Completion tasks={snapshot.tasks} />
    </div>
    <RecentReceipt snapshot={snapshot} stale={stale} />
  </section>;
}

// The Center emits run.completed for both current and historical receipts.
// Use its sequence and exact Run ID, never the task's latest assignment.
export function RecentReceipt({ snapshot, stale }: Props) {
  const receipt = snapshot.events?.reduce<Event | undefined>((last, event) =>
    event.kind === 'run.completed' && event.object_id && Number.isSafeInteger(event.sequence) && event.sequence > (last?.sequence ?? 0)
      ? event : last, undefined);
  if (!receipt) return null;
  const run = snapshot.runs?.find((item) => item.id === receipt.object_id);
  if (!run) return null;
  const task = snapshot.tasks?.find((item) => item.id === run.task_id);
  const state = !run.quiescent ? '停止未确认'
    : ['succeeded', 'failed', 'stopped'].includes(run.state) ? stateLabel(run.state) : '结束状态待核对';
  return <div className="overview-receipt" role="region" aria-label="最近 Runner 回执">
    <a href={`#runs?id=${encodeURIComponent(run.id)}`}>
      <span><Icon name="clock" size={15} />{stale ? '上次读到的回执' : '最近 Runner 回执'}</span>
      <strong>{task?.title || '未命名任务'}</strong>
      <span>{roleLabel(run.kind)} · {run.tool} · {stale ? '上次状态' : '运行状态'}：{state}</span>
      <time dateTime={receipt.time}>入账 {time(receipt.time)}</time>
      <Icon name="arrow" size={16} />
    </a>
  </div>;
}
