import { useState } from 'react';
import type { Requirement } from '../api.generated';
import { Feedback, time } from '../components/ui';

type Props = { requirement: Pick<Requirement, 'id' | 'title' | 'created_at'>; withdrawn: boolean };

export function RunnerRequirementReceipt({ requirement, withdrawn }: Props) {
  const [copy, setCopy] = useState<'copied' | 'failed'>();

  async function copyID() {
    try {
      await navigator.clipboard.writeText(requirement.id);
      setCopy('copied');
    } catch {
      setCopy('failed');
    }
  }

  return <>
    <p>{requirement.title} <small className="muted">· 已记录 {time(requirement.created_at)}</small></p>
    {withdrawn && <p><strong>已撤回。</strong>无需重新提交。可把原需求 ID 提供给 Owner，在中心需求池的「版本历史」核对原因。</p>}
    <div className="runner-receipt-id">
      <code>{requirement.id}</code>
      <button type="button" className="secondary" onClick={() => void copyID()}>复制需求 ID</button>
    </div>
    <Feedback notice={copy === 'copied' ? '需求 ID 已复制。' : undefined}
      error={copy === 'failed' ? '无法访问剪贴板，请选中上方需求 ID 手动复制。' : undefined} />
  </>;
}
