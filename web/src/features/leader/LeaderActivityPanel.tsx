import { useState } from 'react';
import type { LeaderActivityEvent, LeaderExecution, Snapshot } from '../../api.generated';
import { ApiClient } from '../../api/client';
import { time } from '../../components/ui';
import { mergeActivity, useLeaderActivity, useLeaderHistory } from './useLeaderActivity';
import { LeaderBusinessProgress } from './LeaderBusinessProgress';

function executionTitle(execution: LeaderExecution) {
  if (execution.state === 'history_only' || execution.state === 'history_unavailable') return '历史活动';
  if (execution.purpose === 'continuous_planning') return '持续规划 · 原份额下一阶段';
  if (execution.purpose === 'document_proposal') return '生成文档补充提案';
  if (execution.source_kind === 'scope_request') return '范围申请评估';
  if (execution.purpose === 'failure_recovery' || execution.source_kind === 'failure_assessment') return '失败与恢复方案评估';
  return execution.ref.kind === 'initialization' ? '项目初始化' : execution.purpose === 'consultation'
    ? '咨询与建议' : execution.source_id ? '需求变更评估' : '目标规划';
}

function defaultExecution(executions: LeaderExecution[], events: LeaderActivityEvent[]) {
  const priority = (v: LeaderExecution) => ['running', 'unknown_live', 'cancel_requested'].includes(v.state) ? 2 : v.state === 'queued' ? 1 : 0;
  const latest = (v: LeaderExecution) => events.reduce((seq, e) => e.execution.id === v.ref.id ? Math.max(seq, e.sequence) : seq, 0);
  return [...executions].sort((a, b) => priority(b) - priority(a) || latest(b) - latest(a)
    || Number(b.ref.kind === 'planning') - Number(a.ref.kind === 'planning'))[0];
}

// Stable public descriptions, independent of any model/CLI text, including
// legacy Center pages. A tool event describes only that event, never a
// confirmed read, change, task, business outcome, or execution stop.
const eventLabel: Record<string, string> = {
  started: '执行进程已启动',
  message: '收到 Leader 公开消息（未作为业务成果）',
  tool_started: '工具步骤已开始',
  tool_completed: '工具步骤已返回',
  plan: '收到计划信息（待中心核对）',
  result_received: '收到执行结果，等待中心核对',
  turn_finished: '执行轮次已返回（不代表业务完成）',
  turn_failed: '执行轮次返回失败',
  gap: '部分技术活动已省略',
};
const statusKinds = new Set(['started', 'result_received', 'turn_finished', 'turn_failed']);

function EventList({ events, current, diagnostic = false }: {
  events: LeaderActivityEvent[]; current?: LeaderExecution; diagnostic?: boolean;
}) {
  if (events.length === 0) return <p className="leader-timeline-empty muted">{diagnostic ? '暂无技术活动。' : '此执行暂无状态里程碑。'}</p>;
  return <ol className={`leader-timeline ${diagnostic ? 'leader-diagnostic-timeline' : ''}`}
    aria-label={diagnostic ? 'Leader 技术活动' : 'Leader 状态里程碑'}>
    {events.map(event => <li key={event.sequence} data-event-sequence={event.sequence} className={`leader-event leader-event-${event.kind}`}>
      <time dateTime={event.time}>{time(event.time)}
        {event.execution.generation !== current?.ref.generation && ' · 先前尝试'}
      </time>
      <p>{eventLabel[event.kind] ?? '收到技术状态'}</p>
    </li>)}
  </ol>;
}

export function LeaderActivityPanel({ client, snapshot }: { client: ApiClient; snapshot?: Snapshot }) {
  const activity = useLeaderActivity(client);
  const [selected, setSelected] = useState<{ id: string; kind: string; title: string }>();
  const executions = activity.page?.executions ?? [];
  const selectedHead = executions.find(item => item.ref.id === selected?.id && item.ref.kind === selected?.kind);
  const history = useLeaderHistory(client, selected?.id ?? '', selected?.kind ?? '');
  const historicalHead = history.history?.executions?.[0];
  const current = selectedHead ?? (selected && historicalHead?.ref.id === selected.id && historicalHead.ref.kind === selected.kind
    ? historicalHead : !selected ? defaultExecution(executions, activity.events) : undefined);
  const records = history.history && selected
    ? mergeActivity(activity.events.filter(event => event.execution.id === selected.id && event.execution.kind === selected.kind), history.history) : activity.events;
  const events = records.filter(event => event.execution.id === current?.ref.id && event.execution.kind === current?.ref.kind);
  // The fixed kind allowlist wins over any priority value in a page. Even
  // a legacy or malformed message cannot appear as a confirmed milestone.
  const milestones = events.filter(event => statusKinds.has(event.kind)
    && (event as LeaderActivityEvent & { priority?: string }).priority !== 'diagnostic');
  const diagnostics = events.filter(event => !milestones.includes(event));
  const historicalSelection = !!selected && !selectedHead;
  return (
    <section className="panel leader-activity" aria-labelledby="leader-activity-title">
      <header className="leader-section-header">
        <h2 id="leader-activity-title">实时业务进度</h2>
        <span className={`leader-connection ${activity.connected ? 'is-connected' : 'muted'}`} role="status"><i aria-hidden="true" />{activity.connected ? '已连接' : '未连接'}</span>
      </header>
      {activity.error && <p role="alert">{activity.error}
        <button className="text-button" onClick={activity.reconnect}>重新连接</button>
      </p>}
      <label className="leader-execution-picker">查看记录
        <select value={selected?.id ?? current?.ref.id ?? ''} onChange={event => {
          const item = executions.find(entry => entry.ref.id === event.target.value);
          if (item) setSelected({ id: item.ref.id, kind: item.ref.kind, title: executionTitle(item) });
          else if (!event.target.value) setSelected(undefined);
        }}>
          {!executions.length && !selected && <option value="">暂无执行记录</option>}
          {historicalSelection && <option value={selected.id}>{selected.title} · 已选历史记录</option>}
          {executions.map((item, index) => <option key={item.ref.id} value={item.ref.id}>
            {executionTitle(item)} · 第 {executions.length - index} 条
          </option>)}
          {selected && <option value="">自动跟随当前执行</option>}
        </select>
      </label>
      {history.error && <p role="alert">{history.error} 请重新选择记录以重试。</p>}
      <LeaderBusinessProgress execution={current} title={current ? executionTitle(current) : undefined}
        snapshot={snapshot} queriedAt={historicalSelection ? history.history?.queried_at : activity.page?.queried_at}
        connected={activity.connected && !historicalSelection} />
      <div className="leader-milestone-header"><h3>执行状态</h3><span className="muted">只显示中心公开状态</span></div>
      <EventList events={milestones} current={current}/>
      {!events.length && <p className="muted">{current ? '此执行尚无公开活动记录。' : 'Leader 开始工作后，公开活动会显示在这里。'}</p>}
      {diagnostics.some(event => event.kind === 'gap') && <small className="leader-history-note">部分技术活动因输出限制已省略。</small>}
      <details className="leader-technical-activity">
        <summary>技术活动（{diagnostics.length} 条）</summary>
        <p className="muted">工具开始、返回与公开消息只用于定位执行过程，不代表已读文件、完成任务或通过审批。原始命令、日志和内部推理不展示。</p>
        <EventList events={diagnostics} current={current} diagnostic/>
      </details>
      {(activity.truncated || history.history?.truncated) && <small className="leader-history-note">仅保留最近的活动，早期记录已省略。</small>}
    </section>
  );
}
