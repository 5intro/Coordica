import type { Page } from '../App';
import { GlassDock, type DockItem } from '../components/material/GlassDock';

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
const dockPages: DockItem[] = [
  { id: 'overview', name: '总览', icon: 'home' }, { id: 'requirements', name: '需求池', icon: 'idea' },
  { id: 'tasks', name: '任务池', icon: 'task' }, { id: 'candidates', name: '审查池', icon: 'review' },
  { id: 'blocks', name: '阻断池', icon: 'block' }, { id: 'agents', name: 'Agent 管理', icon: 'agents' },
  { id: 'documents', name: '文档', icon: 'document' },
  { id: 'planning', name: 'Leader 活动', icon: 'activity' },
  { id: 'testing', name: '测试中心', icon: 'test' }, { id: 'settings', name: '设置', icon: 'settings' },
];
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

export function WorkspaceDock({ page, navigate }: Props) {
  return <GlassDock label="工作台页面" items={dockPages}
    active={isSettingsPage(page) || relatedPages.some((entry) => entry.id === page) ? 'settings' : page}
    onSelect={(id) => navigate(id as Page)} appearance={dockAppearance} />;
}

const runnerPages = [
  ...dockPages.map((entry) => entry.id === 'planning' ? { ...entry, id: 'leader', name: '向 Leader 提要求' } : entry),
] satisfies readonly DockItem[];
export type RunnerPage = 'overview' | 'requirements' | 'tasks' | 'candidates' | 'blocks' | 'agents' | 'documents' | 'leader' | 'testing' | 'settings' | 'history';

export function RunnerDock({ page, navigate }: { page: RunnerPage; navigate: (page: RunnerPage) => void }) {
  return <GlassDock label="本机工作台页面" items={runnerPages} active={page === 'history' ? 'tasks' : page}
    onSelect={(id) => navigate(id as RunnerPage)} appearance={dockAppearance} />;
}
