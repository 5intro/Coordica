import { workspaceDockActive, workspaceDockItems, type Page, type RunnerPage, type WorkspaceRole, type WorkspacePage } from './workspacePages';
import { GlassDock } from '../components/material/GlassDock';

type Props = { page: Page; navigate: (page: Page) => void };
const settingsPages: { id: Page; label: string }[] = [
  { id: 'settings', label: '项目' }, { id: 'automation', label: '系统' }, { id: 'connection', label: '接入' },
];
const relatedPages: { id: Page; label: string }[] = [
  { id: 'initialization', label: '项目准备' }, { id: 'runs', label: '运行与恢复' }, { id: 'audit', label: '审计记录' },
];
const projectSections = [
  { id: 'control', label: '项目控制' }, { id: 'publication', label: '代码集成' },
  { id: 'policy', label: '政策与检查' }, { id: 'backup', label: '备份与导出' },
] as const;
export type SettingsSection = typeof projectSections[number]['id'];

export function settingsSection(id?: string): SettingsSection {
  return projectSections.find((item) => item.id === id)?.id ?? 'control';
}

export function isSettingsPage(page: Page) {
  return settingsPages.some((item) => item.id === page);
}
const dockAppearance = { motion: true, refraction: true };

export function SettingsNavigation({ page, navigate, section = 'control', hasProject = false }: Props & {
  section?: SettingsSection;
  hasProject?: boolean;
}) {
  if (isSettingsPage(page)) return <nav className="settings-categories" aria-label="设置分类">
    <div className="settings-category-group">
      <p>项目</p>
      {hasProject ? projectSections.map((item) => <a key={item.id} href={`#settings?id=${item.id}`}
        aria-current={page === 'settings' && section === item.id ? 'page' : undefined}>{item.label}</a>)
        : <a href="#settings" aria-current={page === 'settings' ? 'page' : undefined}>项目设置</a>}
    </div>
    <div className="settings-category-group">
      <p>接入与运行</p>
      <a href="#connection" aria-current={page === 'connection' ? 'page' : undefined}>Runner 配对与接入</a>
      <a href="#agents">工具与模型 <small>Agent 管理 <span aria-hidden="true">→</span></small></a>
      <a href="#automation" aria-current={page === 'automation' ? 'page' : undefined}>系统自动化</a>
    </div>
    <div className="settings-category-group">
      <p>相关工作台</p>
      {relatedPages.map((item) => <a key={item.id} href={`#${item.id}`}>{item.label}</a>)}
    </div>
  </nav>;

  if (!relatedPages.some((item) => item.id === page)) return null;
  return <>
    <nav className="settings-switch" aria-label="管理与设置">
      {settingsPages.map((item) => <button key={item.id} onClick={() => navigate(item.id)}>{item.label}</button>)}
    </nav>
    <button className="text-button" onClick={() => navigate('settings')}>返回设置</button>
  </>;
}

export function RoleWorkspaceDock<P extends WorkspacePage>({ role, page, navigate }: { role: WorkspaceRole; page: P; navigate: (page: P) => void }) {
  return <GlassDock label={role === 'owner' ? '工作台页面' : '本机工作台页面'} items={workspaceDockItems(role)}
    active={workspaceDockActive(role, page)} onSelect={id => navigate(id as P)} appearance={dockAppearance} />;
}
export function WorkspaceDock({ page, navigate }: Props) {
  return <RoleWorkspaceDock role="owner" page={page} navigate={navigate} />;
}
export type { RunnerPage } from './workspacePages';
export function RunnerDock({ page, navigate }: { page: RunnerPage; navigate: (page: RunnerPage) => void }) {
  return <RoleWorkspaceDock role="node" page={page} navigate={navigate} />;
}
