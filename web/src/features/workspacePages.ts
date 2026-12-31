import type { DockItem } from '../components/material/GlassDock';

/** Shared semantic navigation. The role endpoint names remain stable for old
 * deep links (planning/leader and runs/history); data authority is independent. */
export type Page = 'documents' | 'initialization' | 'planning' | 'automation' | 'blocks' | 'agents' | 'overview' | 'requirements' | 'tasks' | 'runs' | 'candidates' | 'audit' | 'settings' | 'connection' | 'testing';
export type RunnerPage = 'overview' | 'requirements' | 'tasks' | 'candidates' | 'blocks' | 'agents' | 'documents' | 'leader' | 'testing' | 'settings' | 'history';
export type WorkspaceRole = 'owner' | 'node';
export type WorkspacePage = Page | RunnerPage;
type Entry = {
  owner: Page; node?: RunnerPage; name: string; nodeName?: string; icon?: DockItem['icon'];
  ownerDock?: boolean; nodeDock?: boolean; ownerParent?: Page; nodeParent?: RunnerPage;
};
export const workspacePages: readonly Entry[] = [
  { owner:'overview',node:'overview',name:'总览',icon:'home',ownerDock:true,nodeDock:true },
  { owner:'requirements',node:'requirements',name:'需求池',icon:'idea',ownerDock:true,nodeDock:true },
  { owner:'tasks',node:'tasks',name:'任务池',icon:'task',ownerDock:true,nodeDock:true },
  { owner:'candidates',node:'candidates',name:'审查池',icon:'review',ownerDock:true,nodeDock:true },
  { owner:'blocks',node:'blocks',name:'阻断池',icon:'block',ownerDock:true,nodeDock:true },
  { owner:'agents',node:'agents',name:'Agent 管理',icon:'agents',ownerDock:true,nodeDock:true },
  { owner:'documents',node:'documents',name:'文档',icon:'document',ownerDock:true,nodeDock:true },
  { owner:'planning',node:'leader',name:'Leader 活动',nodeName:'向 Leader 提要求',icon:'activity',ownerDock:true,nodeDock:true },
  { owner:'testing',node:'testing',name:'测试中心',icon:'test',ownerDock:true,nodeDock:true },
  { owner:'settings',node:'settings',name:'设置',icon:'settings',ownerDock:true,nodeDock:true },
  { owner:'runs',node:'history',name:'运行与节点',nodeName:'执行记录',ownerParent:'settings',nodeParent:'tasks' },
  { owner:'initialization',name:'项目准备',ownerParent:'settings' },
  { owner:'automation',name:'系统自动化',ownerParent:'settings' },
  { owner:'connection',name:'中心配置与接入',ownerParent:'settings' },
  { owner:'audit',name:'审计记录',ownerParent:'settings' },
];
export const ownerRoutes = workspacePages.map(page => ({ id: page.owner }));
export const runnerRoutes = workspacePages.flatMap(page => page.node ? [{ id: page.node }] : []);
export function pageDescriptor(role: WorkspaceRole, page: WorkspacePage) {
  return workspacePages.find(entry => (role === 'owner' ? entry.owner : entry.node) === page);
}
export function workspacePageName(role: WorkspaceRole, page: WorkspacePage) {
  const entry = pageDescriptor(role,page);
  return role === 'node' ? entry?.nodeName ?? entry?.name : entry?.name;
}
export function workspaceDockItems(role: WorkspaceRole): DockItem[] {
  return workspacePages.flatMap(entry => {
    const id = role === 'owner' ? entry.owner : entry.node;
    const dock = role === 'owner' ? entry.ownerDock : entry.nodeDock;
    return dock && id && entry.icon ? [{id,name: workspacePageName(role,id)!,icon:entry.icon}] : [];
  });
}
export function workspaceDockActive(role: WorkspaceRole, page: WorkspacePage) {
  const entry = pageDescriptor(role,page);
  return (role === 'owner' ? entry?.ownerParent : entry?.nodeParent) ?? page;
}
