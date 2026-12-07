import { DSHDispatch } from './DSHDispatch';
import { useState } from 'react';
import type { DSHFollowupDecision, DSHResumeAuthorization, Task } from '../api.generated';
import type { ApiClient } from '../api/client';
import type { useAction } from '../hooks/useAction';

const receiptLabels: Record<string, string> = {
  prepare_requested: '等待原 Runner 在时限内核对并登记正文摘要',
  prepare_receipt_unknown: '已领取，本机准备回执未知；请勿重试',
  prepared_no_send: '原 Runner 已持久登记第二问摘要，未发送至 DSH',
  prepare_expired: '准备时限已过，原 Runner 未领取',
  input_authorized: '第二问已单独授权，等待原 Runner 领取',
  input_claimed_no_send: 'Center 已记录领取，未发送至 DSH',
  input_revoked: '第二问授权已撤销',
  input_expired: '原会话续接已被请求或领取，第二问授权已失效',
};

const resourceLabels: Record<string, string> = {
  reserved_no_send: '已预留资源，尚未发送',
  reserved_dispatch_possible: '已领取，资源保留至可核验结算',
  settled_from_receipt: '已按执行及关闭回执结算',
  released_unsent: '已手动释放，未发送',
  expired_unsent: '预留已到期并归还，未发送',
  invalidated_unsent: '授权已失效并归还资源，未发送',
};

export function DSHFollowup({ record, task, client, action, enabled, prepare, send }: {
  record: DSHResumeAuthorization; task: Task; client: ApiClient; action: ReturnType<typeof useAction>; enabled: boolean; prepare: boolean; send: boolean;
}) {
  const [input, setInput] = useState('');
  const [seconds, setSeconds] = useState('15');
  const receipt = record.followup;
  const hold = receipt?.resource_hold;
  if (!receipt && (!enabled || record.state !== 'authorized')) return null;
  const path = `/dsh-resume-authorizations/${encodeURIComponent(record.evidence.scope.run_id)}`;
  const bytes = new TextEncoder().encode(input);

  function authorize(prepareOnly: boolean) {
    void action.execute(async () => {
      if (!globalThis.crypto?.subtle) throw new Error('请从 HTTPS 或本机回环工作台核对输入摘要。');
      const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes));
      const decision: DSHFollowupDecision = {
        evidence_id: record.id, expected_link_revision: record.evidence.link_revision,
        ...(prepareOnly ? { prepare_only: true } : {}), input, input_sha256: Array.from(digest, (byte) => byte.toString(16).padStart(2, '0')).join(''),
      };
      return client.write(path + '/authorize-followup', decision);
    }, '已登记这段第二问的授权。');
  }

  return <section aria-label="同会话第二问">
    <h4>同会话第二问</h4>
    {receipt ? <>
      <p role="status">{receipt.dispatch ? '原 Runner 已核对第二问摘要' : receiptLabels[receipt.state] || '第二问状态待核对'}</p>
      <p>输入 SHA-256 <code>{receipt.input_sha256}</code></p>
      {receipt.expires_at_ms !== undefined && <p>准备截止时间 <time dateTime={new Date(receipt.expires_at_ms).toISOString()}>{new Date(receipt.expires_at_ms).toLocaleTimeString()}</time></p>}
      {receipt.state === 'prepared_no_send' && record.state === 'authorized' && prepare && !hold && <>
        <p>为这段输入临时占用原 Runner 的一个槽位和任务独占资源。只要仍能确认未发送，Center 会在预留到期时归还资源，也可提前手动释放。</p>
        <label>预留秒数（1–60）<input type="number" min={1} max={60} value={seconds} onChange={(event) => setSeconds(event.target.value)} /></label>
        <button type="button" disabled={action.busy || !Number.isInteger(Number(seconds)) || Number(seconds) < 1 || Number(seconds) > 60}
          onClick={() => void action.execute(() => client.write(path + '/reserve-followup', {
            confirmation_id: receipt.id, input_sha256: receipt.input_sha256, seconds: Number(seconds),
          }), '请核对资源预留回执。')}>预留第二问资源（不发送）</button>
      </>}
      {hold && <>
        <p role="status">{resourceLabels[hold.state] ?? '资源状态待核对'} · {hold.seconds} 秒</p>
        {hold.state === 'reserved_no_send' && <p>预留截止时间 <time dateTime={new Date(hold.until_ms).toISOString()}>{new Date(hold.until_ms).toLocaleTimeString()}</time></p>}
        {hold.state === 'reserved_no_send' && (!receipt.dispatch || receipt.dispatch.state === 'awaiting_original_runner') && <button type="button" disabled={action.busy}
          onClick={() => void action.execute(() => client.write(path + '/release-followup', {
            confirmation_id: receipt.id, hold_id: hold.id,
          }), '请核对最新预留和发送回执。')}>释放预留资源</button>}
      </>}
      {hold && (send || receipt.dispatch) && <DSHDispatch record={record} client={client} action={action} path={path} enabled={send} />}
      {receipt.state === 'input_claimed_no_send' && <p>若领取响应丢失，请保留此记录。Center 无法确认原 Runner 是否收到了正文。</p>}
      {receipt.state === 'input_authorized' && <>
        <p>在原 Runner 领取并核对正文后，可刷新查看回执。</p>
        <code>coordica runtime-session dsh assignment-evidence --paired-runner-data &quot;&lt;原 Runner 数据目录&gt;&quot; --run {record.evidence.scope.run_id} --claim-followup-input</code>
      </>}
      {(receipt.state === 'input_authorized' || receipt.state === 'prepare_requested') && <>
        <button type="button" disabled={action.busy} onClick={() => void action.execute(() => client.write(path + '/revoke-followup', {
          confirmation_id: receipt.id, input_sha256: receipt.input_sha256,
        }), '已撤销第二问授权。')}>撤销第二问授权</button>
      </>}
    </> : <>
      <p>此试点只把下方正文交给原 Runner 核对一次。先执行原会话续接会使未领取的第二问授权失效。</p>
      <p>任务：{task.title} · 允许路径：{task.allowed_paths?.join('、') || '未记录'}</p>
      <label>第二问正文<textarea value={input} disabled={action.busy} onChange={(event) => setInput(event.target.value)} /></label>
      {bytes.length > 65536 && <p role="alert">第二问正文超过 64 KiB。</p>}
      <button type="button" disabled={action.busy || !task.allowed_paths?.length || !input.trim() || bytes.length > 65536} onClick={() => authorize(false)}>确认这段第二问（仅交付，不发送）</button>
      {prepare && <button type="button" disabled={action.busy || !task.allowed_paths?.length || !input.trim() || bytes.length > 65536}
        onClick={() => authorize(true)}>让原 Runner 在一分钟内登记摘要（不发送）</button>}
    </>}
  </section>;
}
