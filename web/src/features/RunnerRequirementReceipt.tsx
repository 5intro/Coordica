import { useState } from 'react';
import type { Requirement } from '../api.generated';
import { Feedback, time } from '../components/ui';

export function RunnerRequirementReceipt({ requirement }: { requirement: Pick<Requirement, 'id' | 'title' | 'created_at'> }) {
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
    <div className="runner-receipt-id">
      <code>{requirement.id}</code>
      <button type="button" className="secondary" onClick={() => void copyID()}>复制需求 ID</button>
    </div>
    <Feedback notice={copy === 'copied' ? '需求 ID 已复制。' : undefined}
      error={copy === 'failed' ? '无法访问剪贴板，请选中上方需求 ID 手动复制。' : undefined} />
  </>;
}
