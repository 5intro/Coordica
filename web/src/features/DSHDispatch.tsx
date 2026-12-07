import { useState } from 'react';
import type { DSHResumeAuthorization } from '../api.generated';
import type { ApiClient } from '../api/client';
import type { useAction } from '../hooks/useAction';

const notices: Record<string, string> = {
  awaiting_original_runner: '已授权发送，等待原 Runner 领取。',
  handoff_unknown: '领取已登记，尚无续接或发送回执。',
  resume_intent: '原 Runner 已登记续接意图，尚无提示词发送回执。',
  prompt_intent: '提示词已获准发送，结果未知。请让原配对 Runner 保持工作台续接试点在线并刷新。补报无需开启第二问发送或恢复项目。它会从本机账本核对已保存的第二轮终态、用时和关闭回执，再向 Center 补报。请勿重新发送。',
  outcome_unknown: '第二问结果未知，资源保留待核对。Center 尚未收到可匹配的第二轮终态和进程关闭回执。请在原 Runner 只读查看此 Run 的记录；缺少原回执时保留预留，请勿重发。',
  withdrawn_after_take: '已撤销后续发送，资源保留待核对。',
  withdrawn_unsent: '已取消待领取的发送授权。第二问未发送。',
};
const results: Record<string,string> = {completed:'已完成', failed:'失败', interrupted:'已中断', rejected:'被拒绝'};

export function DSHDispatch({record, client, action, path, enabled}: {
  record: DSHResumeAuthorization; client: ApiClient; action: ReturnType<typeof useAction>; path: string; enabled: boolean;
}) {
  const [text, setText] = useState('');
  const f = record.followup;
  const hold = f?.resource_hold;
  if (!f || !hold) return null;
  const dispatch = f.dispatch;
  if (dispatch) return <section aria-label="第二问执行回执">
    <p role="status">{dispatch.state === 'settled' ? `第二问${results[dispatch.receipt?.status ?? ''] ?? '状态待核对'}，已结算 ${dispatch.charged_seconds} 秒。` : notices[dispatch.state] ?? '发送状态待核对。'}</p>
    {['prompt_intent', 'outcome_unknown'].includes(dispatch.state) && <details>
      <summary>在原 Runner 只读核对回执</summary>
      <p>将占位符替换为原配对 Runner 数据目录的绝对路径。核对此 Run 的第二轮、Binding 代次、打开与关闭命令。</p>
      <code>coordica runtime-session dsh assignment-resume --paired-runner-data &quot;&lt;原 Runner 数据目录&gt;&quot; --run {record.evidence.scope.run_id} --status</code>
    </details>}
    {dispatch.state === 'settled' && dispatch.receipt?.used_seconds !== undefined &&
      <p>原 Runner 回执记录用时 {dispatch.receipt.used_seconds} 秒。Center 的资源占用结算以本次预留为上限。</p>}
    {dispatch.receipt?.output_sha256 && <p>结果 SHA-256 <code>{dispatch.receipt.output_sha256}</code></p>}
    {['handoff_unknown','resume_intent'].includes(dispatch.state) && <button disabled={action.busy} onClick={() => void action.execute(() =>
      client.write(path + '/release-followup', {confirmation_id:f.id,hold_id:hold.id}), '请查看最新发送及资源回执。')}>撤销尚未准许的提示词发送</button>}
  </section>;
  if (!enabled || record.state !== 'authorized' || hold.state !== 'reserved_no_send') return null;
  return <section aria-label="授权发送第二问">
    <label>核对将实际发送的第二问全文<textarea value={text} onChange={e => setText(e.target.value)} /></label>
    <p>原 Runner 将在此预留内续接原会话并提交这段输入一次。</p>
    <button type="button" disabled={action.busy || !text.trim() || new TextEncoder().encode(text).length > 65536}
      onClick={() => void action.execute(async () => {
        if (!globalThis.crypto?.subtle) throw new Error('请从 HTTPS 或本机回环工作台核对输入摘要。');
        const bytes = new Uint8Array(await crypto.subtle.digest('SHA-256',new TextEncoder().encode(text)));
        const hash = Array.from(bytes, b => b.toString(16).padStart(2,'0')).join('');
        if (hash !== f.input_sha256) throw new Error('全文与已确认的第二问不同，请核对空白和换行。');
        return client.write(path + '/dispatch-followup', {confirmation_id:f.id,hold_id:hold.id,input_sha256:hash,input:text});
      },'已提交本次发送授权，请刷新查看原 Runner 回执。')}>确认在原会话发送一次</button>
  </section>;
}
