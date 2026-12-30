import type { ReactNode } from 'react';

type Props = {
  homeLabel: string;
  onHome: () => void;
  actions: ReactNode;
  children: ReactNode;
  footer: ReactNode;
  dock: ReactNode;
  overlays?: ReactNode;
  className?: string;
};

// Only the frame is shared. Each local entry owns its own navigation, data and actions.
export function WorkspaceShell({ homeLabel, onHome, actions, children, footer, dock, overlays, className }: Props) {
  return <div className={className ? `workspace ${className}` : 'workspace'}>
    <a href="#main-content" className="skip-link" onClick={(event) => {
      event.preventDefault();
      document.getElementById('main-content')?.focus();
    }}>跳转到主要内容</a>
    <div className="workspace-ambient" aria-hidden="true" />
    <header className="workspace-topbar">
      <button className="workspace-brand" aria-label={homeLabel} onClick={onHome}>
        <span className="wordmark">Coordica<span className="wordmark-dot" /></span>
      </button>
      <div className="workspace-top-actions">{actions}</div>
    </header>
    <div className="main-shell">
      <main id="main-content" tabIndex={-1}>
        {children}
        <footer className="workbench-footer">{footer}</footer>
      </main>
    </div>
    {dock}
    {overlays}
  </div>;
}
