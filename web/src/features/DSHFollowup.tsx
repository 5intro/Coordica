import { useState } from 'react';
import type { DSHFollowupDecision, DSHResumeAuthorization, Task } from '../api.generated';
import type { ApiClient } from '../api/client';
import type { useAction } from '../hooks/useAction';

const receiptLabels: Record<string, string> = {
  input_authorized: '第二问已单独授权，等待原 Runner 领取',
  input_claimed_no_send: 'Center 已记录领取，未发送至 DSH',
  input_revoked: '第二问授权已撤销',
  input_expired: '原会话续接已被请求或领取，第二问授权已失效',
};

export function DSHFollowup({ record, task, client, action, enabled }: {
  record: DSHResumeAuthorization; task: Task; client: ApiClient; action: ReturnType<typeof useAction>; enabled: boolean;
}) {
  const [input, setInput] = useState('');
  const receipt = record.followup;
  if (!receipt && (!enabled || record.state !== 'authorized')) return null;
  const path = `/dsh-resume-authorizations/${encodeURIComponent(record.evidence.scope.run_id)}`;
  const bytes = new TextEncoder().encode(input);

  function authorize() {
    void action.execute(async () => {
      if (!globalThis.crypto?.subtle) throw new Error('请从 HTTPS 或本机回环工作台核对输入摘要。');
      const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes));
      const decision: DSHFollowupDecision = {
        evidence_id: record.id, expected_link_revision: record.evidence.link_revision,
        input, input_sha256: Array.from(digest, (byte) => byte.toString(16).padStart(2, '0')).join(''),
      };
      return client.write(path + '/authorize-followup', decision);
    }, '已登记这段第二问的授权。');
  }

  return <section aria-label="同会话第二问">
    <h4>同会话第二问</h4>
    {receipt ? <>
      <p role="status">{receiptLabels[receipt.state] || '第二问状态待核对'}</p>
      <p>输入 SHA-256 <code>{receipt.input_sha256}</code></p>
      {receipt.state === 'input_claimed_no_send' && <p>若领取响应丢失，请保留此记录。Center 无法确认原 Runner 是否收到了正文。</p>}
      {receipt.state === 'input_authorized' && <>
        <p>在原 Runner 领取并核对正文后，可刷新查看回执。</p>
        <code>coordica runtime-session dsh assignment-evidence --paired-runner-data &quot;&lt;原 Runner 数据目录&gt;&quot; --run {record.evidence.scope.run_id} --claim-followup-input</code>
        <button type="button" disabled={action.busy} onClick={() => void action.execute(() => client.write(path + '/revoke-followup', {
          confirmation_id: receipt.id, input_sha256: receipt.input_sha256,
        }), '已撤销第二问授权。')}>撤销第二问授权</button>
      </>}
    </> : <>
      <p>此试点只把下方正文交给原 Runner 核对一次。先执行原会话续接会使未领取的第二问授权失效。</p>
      <p>任务：{task.title} · 允许路径：{task.allowed_paths?.join('、') || '未记录'}</p>
      <label>第二问正文<textarea value={input} disabled={action.busy} onChange={(event) => setInput(event.target.value)} /></label>
      {bytes.length > 65536 && <p role="alert">第二问正文超过 64 KiB。</p>}
      <button type="button" disabled={action.busy || !task.allowed_paths?.length || !input.trim() || bytes.length > 65536} onClick={authorize}>确认这段第二问（仅交付，不发送）</button>
    </>}
  </section>;
}
