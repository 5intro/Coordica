import { useState } from 'react';
import type { ApiClient } from '../api/client';
import type { Event } from '../api.generated';
import { Empty, SectionTitle, time } from '../components/ui';
import { CommandReviewAudit, commandEventLabel, reviewID } from './CommandReviewAudit';
import { useInitializationConfirmation, type ConfirmationSnapshot } from './initialization/useInitializationConfirmation';

export function AuditPage({ snapshot, client, focusId, stale, refreshVersion }: {
  snapshot: ConfirmationSnapshot; client: ApiClient; focusId?: string; stale: boolean; refreshVersion: number;
}) {
  const events = snapshot.events ?? [];
  if (!focusId) return <Audit events={events} />;
  if (!focusId.startsWith('review_')) {
    return <ConfirmationAudit snapshot={snapshot} client={client} sequence={focusId} snapshotStale={stale} />;
  }
  // Reconcile when the Owner refreshes or a matching event arrives.
  // Unrelated snapshot polling must not trigger further audit queries.
  const latest = events.find((event) => event.object_id === focusId && commandEventLabel(event));
  return <CommandReviewAudit key={`${focusId}:${refreshVersion}:${latest?.sequence}`} id={focusId} client={client} stale={stale} />;
}

const eventLabel = (event: Event): string => commandEventLabel(event) || (event.kind === 'task.leader_approved' ? 'Leader 自动批准任务' : event.kind === 'task.leader_approval_deferred' ? 'Leader 暂缓任务批准' : '');

export function Audit({ events }: { events: Event[] }) {
  const [query, setQuery] = useState('');
  const exact = query.trim();
  const filtered = [...events].sort((a, b) => b.sequence - a.sequence).filter((event) =>
    `${event.kind} ${eventLabel(event)} ${event.actor} ${event.detail} ${event.object_id}`.toLocaleLowerCase().includes(query.toLocaleLowerCase()));
  return <>
    <SectionTitle title="审计记录" />
    <label className="search audit-search">
      <span className="sr-only">搜索审计</span>
      <input type="search" placeholder="搜索动作、操作者或对象" value={query} onChange={(e) => setQuery(e.target.value)} />
    </label>
    {reviewID.test(exact) && !filtered.some((event) => event.object_id === exact && commandEventLabel(event)) &&
      <p><a href={`#audit?id=${exact}`}>按完整编号核对命令回执</a></p>}
    <div className="panel">{filtered.length ? <AuditEvents events={filtered} /> :
      <Empty title="近期审计中没有匹配的记录">中心尚无事件，或当前搜索没有结果。</Empty>}</div>
  </>;
}

export function ConfirmationAudit({ snapshot, client, sequence, snapshotStale }: {
  snapshot: ConfirmationSnapshot; client: ApiClient; sequence: string; snapshotStale: boolean;
}) {
  const validSequence = /^[1-9][0-9]*$/.test(sequence) && Number.isSafeInteger(Number(sequence));
  const { event, message } = useInitializationConfirmation(snapshot, client, validSequence && !snapshotStale);
  const selected = event && String(event.sequence) === sequence ? event : undefined;
  return <>
    <SectionTitle title="审计记录" actions={<a className="secondary" href="#audit">查看近期审计</a>} />
    <div className="panel">{selected ? <AuditEvents events={[selected]} /> :
      <p role="status">{validSequence && !event ? message : '此序号不对应当前约定的确认记录。'}</p>}</div>
  </>;
}

function AuditEvents({ events }: { events: Event[] }) {
  return <div className="table-scroll">
    <table className="audit-table">
      <thead><tr><th>序号 / 时间</th><th>动作</th><th>操作者</th><th>对象与依据</th></tr></thead>
      <tbody>{events.map((event) => <tr key={event.sequence}>
        <td><code>#{event.sequence}</code><small>{time(event.time)}</small></td>
        <td><strong>{eventLabel(event) || event.kind}</strong>
          {eventLabel(event) && <small>{event.kind}</small>}</td>
        <td><code>{event.actor}</code></td>
        <td>{['task.leader_approved','task.leader_approval_deferred'].includes(event.kind) && <a href={`#tasks?id=${encodeURIComponent(event.object_id)}`}>核对任务批准回执</a>}
          {commandEventLabel(event) && <a href={`#audit?id=${event.object_id}`}>核对命令回执</a>}
          <details><summary>技术详情：对象与依据</summary><code>{event.object_id}</code>
          <p className="preserve-lines">{event.detail}</p></details></td>
      </tr>)}</tbody>
    </table>
  </div>;
}
