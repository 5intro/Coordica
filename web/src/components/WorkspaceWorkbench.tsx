import type { ReactNode } from 'react';
import { Feedback } from './ui';
import { WorkspaceShell } from './WorkspaceShell';
import { RoleWorkspaceDock } from '../features/WorkspaceNavigation';
import type { WorkspacePage, WorkspaceRole } from '../features/workspacePages';

/** A single application shell and page surface for both roles. Trusted data
 * adapters and role-specific forms are supplied as slots; no Owner client is
 * created or shared with Runner here. */
export function WorkspaceWorkbench<P extends WorkspacePage>({ role, page, navigate, ready, controls, footer, overlays, children, error, notice, navigation }: {
  role: WorkspaceRole; page: P; navigate: (page: P, id?: string) => void; ready: boolean;
  controls: ReactNode; footer: ReactNode; overlays?: ReactNode; children: ReactNode;
  error?: string; notice?: string; navigation?: ReactNode;
}) {
  return <WorkspaceShell className={role === 'node' ? 'runner-workspace' : undefined}
    homeLabel={role === 'node' ? 'Coordica 本机概览' : 'Coordica 项目概览'} onHome={() => navigate('overview' as P)}
    actions={controls} footer={footer}
    dock={ready ? <RoleWorkspaceDock role={role} page={page} navigate={navigate}/> : undefined} overlays={overlays}>
    <Feedback error={error} notice={notice}/>
    {navigation}
    <div data-workspace-role={role} data-workspace-page={page}>
      {children}
    </div>
  </WorkspaceShell>;
}

export function WorkspacePageSurface({ page, children }: { page: WorkspacePage; children: ReactNode }) {
  return <div className={`feature-page feature-${page}`}>{children}</div>;
}
