import type { ReactNode } from 'react';
import { Glass } from './material/Glass';
import { PoolInspection } from './material/PoolInspection';

/** Shared list/evidence workspace. The caller supplies only records it is
 * authorized to see and role-specific actions in the inspector. */
export function WorkspaceRecords({ browser, title, outsideResults, children, className = 'management-layout desktop-pool-layout', wrapBrowser = true }: {
  browser: ReactNode; title: string; outsideResults?: string; children: ReactNode;
  className?: string; wrapBrowser?: boolean;
}) {
  return <div className={className}>
    {wrapBrowser ? <div className="pool-browser">{browser}</div> : browser}
    <PoolInspection title={title} outsideResults={outsideResults}>{children}</PoolInspection>
  </div>;
}

export function WorkspaceRecord({ title, meta, selected, onSelect, children, ariaLabel, className = 'collection-item', cardClassName = '' }: {
  title: string; meta?: ReactNode; selected: boolean; onSelect: () => void; children?: ReactNode;
  className?: string; cardClassName?: string; ariaLabel?: string;
}) {
  return <Glass className={`work-card ${cardClassName}`.trim()} radius={14}>
    <button className={className} aria-label={ariaLabel} aria-pressed={selected} onClick={onSelect}>
      <strong>{title}</strong>{meta && <small>{meta}</small>}{children}
    </button>
  </Glass>;
}

/** The receipt fields are shared visual evidence, not action grants. */
export function WorkspaceRecordFacts({ title, body, children, bodyTitle }: {
  title?: string; body?: string; bodyTitle?: string; children?: ReactNode;
}) {
  return <>{title && <h2>{title}</h2>}{bodyTitle && <h3>{bodyTitle}</h3>}
    {body !== undefined && <p className="preserve-lines">{body}</p>}{children}</>;
}
