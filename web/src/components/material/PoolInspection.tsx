import type { ReactNode } from 'react';

/** Pool pages keep selection, evidence and actions alongside a single list. */
export function PoolInspection({ title, outsideResults, children }: { title: string; outsideResults?: string; children: ReactNode }) {
  return <aside className="pool-inspector" aria-label={title}>
    {outsideResults && <p className="pool-selection-notice" role="status">
      <strong>所选记录不在当前筛选结果中</strong>
      <span>详情与操作属于原记录 <code>{outsideResults}</code>。</span>
    </p>}
    {children}
  </aside>;
}
