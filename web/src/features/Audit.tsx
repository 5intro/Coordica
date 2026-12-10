import { useState } from 'react';
import type { ApiClient } from '../api/client';
import type { Event } from '../api.generated';
import { Empty, SectionTitle, time } from '../components/ui';
import { useInitializationConfirmation, type ConfirmationSnapshot } from './initialization/useInitializationConfirmation';

export function Audit({ events }: { events: Event[] }) {
  const [query, setQuery] = useState('');
  const filtered = [...events].sort((a, b) => b.sequence - a.sequence).filter((event) =>
    `${event.kind} ${event.actor} ${event.detail} ${event.object_id}`.toLocaleLowerCase().includes(query.toLocaleLowerCase()));
  return <>
    <SectionTitle title="审计记录" />
    <label className="search audit-search">
      <span className="sr-only">搜索审计</span>
      <input type="search" placeholder="搜索动作、操作者或对象" value={query} onChange={(e) => setQuery(e.target.value)} />
    </label>
    <div className="panel">{filtered.length ? <AuditEvents events={filtered} /> :
      <Empty title="没有匹配的记录">中心尚无事件，或当前搜索没有结果。</Empty>}</div>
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
        <td><strong>{event.kind}</strong></td>
        <td><code>{event.actor}</code></td>
        <td><details><summary>技术详情：对象与依据</summary><code>{event.object_id}</code>
          <p className="preserve-lines">{event.detail}</p></details></td>
      </tr>)}</tbody>
    </table>
  </div>;
}
