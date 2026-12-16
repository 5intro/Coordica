import { useEffect, useState } from 'react';
import { ApiClient, ApiError } from '../api/client';
import type { Event } from '../api.generated';
import { SectionTitle, time } from '../components/ui';

export const reviewID = /^review_[0-9a-f]{32}$/;
const requested = 'runtime.command.requested';
const decided = 'runtime.command.decision_recorded';
const expired = 'runtime.command.expired';

export function commandEventLabel(event: Event) {
  if (!reviewID.test(event.object_id)) return '';
  switch (event.kind) {
    case requested: return '命令审批 · 请求已记录';
    case decided: return '命令审批 · 决定已记录';
    case expired: return '命令审批 · 请求已过期';
    default: return '';
  }
}

// Only the Center's redacted audit is visible. Do not infer the decision,
// delivery, or a live callback from the presence or absence of an event.
function matches(events: Event[], id: string) {
  if (!Array.isArray(events) || !events.length || events.length > 2) return false;
  if (!events.every((e) => e?.object_id === id && typeof e.actor === 'string' && e.actor && e.actor === events[0].actor &&
    e.detail === '' && Number.isSafeInteger(e.sequence) && e.sequence > 0 && typeof e.time === 'string' && Number.isFinite(Date.parse(e.time)))) return false;
  return events[0].kind === requested && (events.length === 1 || (events[1].sequence > events[0].sequence &&
    (events[1].kind === decided || events[1].kind === expired)));
}

type ReceiptRead = { id: string; client: ApiClient; attempt: number; events?: Event[]; message?: string };

export function CommandReviewAudit({ id, client, stale }: { id: string; client: ApiClient; stale: boolean }) {
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<ReceiptRead>();
  const unavailable = '暂时无法核对原请求，请恢复中心连接后重新核对。';
  const missing = '本中心没有可核对的原请求记录。';
  useEffect(() => {
    setResult(undefined);
    if (stale || !reviewID.test(id)) return;
    const controller = new AbortController();
    void client.read<Event[]>(`/audit/command-reviews/${id}`, controller.signal).then((events) => {
      if (controller.signal.aborted) return;
      setResult(matches(events, id) ? { id, client, attempt, events } : { id, client, attempt, message: missing });
    }).catch((error) => {
      if (!controller.signal.aborted) setResult({ id, client, attempt,
        message: error instanceof ApiError && error.code === 'not_found' ? missing : unavailable });
    });
    return () => controller.abort();
  }, [client, id, attempt, stale]);

  const current = result?.id === id && result.client === client && result.attempt === attempt && !stale ? result : undefined;
  const events = current?.events;
  const outcome = events?.[1]?.kind;
  return <>
    <SectionTitle title="命令审批回执" actions={<a className="secondary" href="#audit">查看近期审计</a>} />
    <section className="panel" aria-label="原请求记录">
      {reviewID.test(id) && <p>审批请求 <code>{id}</code></p>}
      {events ? <>
        <h2>{outcome === decided ? '决定已记录' : outcome === expired ? '请求已过期' : '仅查到请求记录'}</h2>
        <p>{outcome === decided ? '审计未记录允许或拒绝的具体选择。原生投递与执行情况未知。'
          : outcome === expired ? '原答复窗口已关闭。过期不代表命令被拒绝或进程已停止。'
          : '尚未查到决定或过期记录。当前能否答复未知。'}</p>
        <ol>{events.map((e) => <li key={e.sequence}>
          <code>#{e.sequence}</code> · {time(e.time)} · {commandEventLabel(e)} · 运行时主体 <code>{e.actor}</code>
        </li>)}</ol>
      </> : <p role="status">{!reviewID.test(id) ? missing : stale ? unavailable : current?.message ?? '正在核对原请求…'}</p>}
      <div className="actions">
        <button type="button" className="secondary" disabled={!current} onClick={() => setAttempt((n) => n + 1)}>重新核对</button>
        <span className="muted">只读本中心的审计记录，不会发送或重发决定。</span>
      </div>
    </section>
  </>;
}
