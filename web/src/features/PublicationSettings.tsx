import { useState } from 'react';
import type { Project, ExternalReviewPolicy } from '../api.generated';
import { ExternalReviewSettings } from './ExternalReviewSettings';
import { ApiClient } from '../api/client';
import { Feedback } from '../components/ui';
import { deliveryMode, NodeDeliveryCapabilities, type DeliveryMode, type DeliveryNode } from './NodeDelivery';
import { useAction } from '../hooks/useAction';

export function PublicationSettings({ project, client, refresh, nodes = [], nodeDeliverySupported = false, nodeCenterMergeSupported = false, snapshotStale = false }: { project: Project; client: ApiClient; refresh: () => void; nodes?: DeliveryNode[]; nodeDeliverySupported?: boolean; nodeCenterMergeSupported?: boolean; snapshotStale?: boolean }) {
  const action = useAction(refresh);
  const [delivery, setDelivery] = useState<DeliveryMode>(deliveryMode(project));
  const [mode, setMode] = useState(project.publication?.mode === 'github' ? 'github' : 'git');
  const [checks, setChecks] = useState((project.publication?.required_checks ?? []).join('\n'));
  const [version, setVersion] = useState(project.version);
  const [provider, setProvider] = useState<ExternalReviewPolicy | undefined>(project.publication?.review_providers?.[0]);
  const names = (provider?.kinds ?? []).map((kind) => provider?.check_names?.[kind]?.trim() ?? '');
  const sourceInvalid = mode === 'github' && provider && (!Number.isSafeInteger(provider.actor_id) || provider.actor_id < 1 || !Number.isSafeInteger(provider.app_id) || provider.app_id < 1 || !names.length || names.some((name) => !name || name === 'coordica/review' || /[\u0000\r\n]/.test(name)) || new Set(names).size !== names.length);
  const stale = version !== project.version || snapshotStale;
  const deliveryInvalid = delivery !== 'center' && (!nodeDeliverySupported || mode !== 'github' ||
    delivery === 'node_center_merge' && !nodeCenterMergeSupported);
  const deliveryLabels: Record<DeliveryMode, string> = {
    center: 'Center 代测代传', node: '节点自主交付（旧策略：节点合并）',
    node_center_merge: '成员自测交付 · Center 最终合并',
  };
  return <section aria-labelledby="publication-settings"><h2 id="publication-settings">代码集成</h2><form className="settings-group" onSubmit={(event) => {
    event.preventDefault();
    if (sourceInvalid || deliveryInvalid || stale || !project.paused || action.busy) return;
    if (delivery !== deliveryMode(project) && (delivery === 'node_center_merge' || deliveryMode(project) === 'node_center_merge') &&
      !window.confirm('确认变更项目交付策略？已授权执行和历史交付证据不自动改写，仓库保护和独立审批仍然适用。')) return;
    void action.execute(async () => { const saved = await client.write<Project>('/project/publication', { expected_version: version, policy: { mode, ...(nodeDeliverySupported ? { delivery_mode: delivery } : {}), required_checks: mode === 'github' ? checks.split('\n').map((value) => value.trim()).filter(Boolean) : [], ...(mode === 'github' && provider ? { review_providers: [provider] } : {}) } }); setVersion(saved.version); }, '发布方式已保存。');
  }}>
    <div className="settings-row publication-mode-row"><label htmlFor="publication-mode">发布方式</label><select id="publication-mode" value={mode} onChange={(event) => setMode(event.target.value)}><option value="git">本地 Git / Git 远端</option><option value="github">GitHub PR</option></select></div>
    {(mode === 'github' || delivery !== 'center') && <div className="settings-row"><label htmlFor="delivery-mode">交付责任</label>
      <select id="delivery-mode" value={delivery} disabled={!nodeDeliverySupported} onChange={(event) => setDelivery(event.target.value as DeliveryMode)}>
        <option value="center">{deliveryLabels.center}</option>
        {(nodeCenterMergeSupported || delivery === 'node_center_merge') && <option value="node_center_merge" disabled={!nodeDeliverySupported || !nodeCenterMergeSupported || mode !== 'github'}>{deliveryLabels.node_center_merge}（推荐）</option>}
        <option value="node" disabled={!nodeDeliverySupported || mode !== 'github'}>{deliveryLabels.node}</option>
      </select></div>}
    {mode === 'github' && !nodeDeliverySupported && <p className="muted">当前中心未报告自主交付能力，尚不可启用。</p>}
    {delivery !== 'center' && mode !== 'github' && <p className="hold">节点自主交付仅支持 GitHub PR；请保留 GitHub 或显式切换回中心代测代传。</p>}
    {delivery === 'node_center_merge' && !nodeCenterMergeSupported && <p className="hold">中心未报告成员自测、Center 合并的策略能力；保持原配置，升级并核验后再保存，不自动切换旧策略。</p>}
    {delivery !== 'center' && <NodeDeliveryCapabilities project={project} nodes={nodes} mode={delivery} />}
    {delivery === 'node' && nodeCenterMergeSupported && <p className="muted">旧策略保留既有配置并允许开发节点最终合并。不会自动迁移；若希望限制最终合并权仅属于 Center，请明确选择新策略。</p>}
    {mode === 'github' && <div className="settings-advanced"><label htmlFor="publication-checks">必需的 GitHub CI 检查</label><textarea id="publication-checks" rows={3} required value={checks} onChange={(event) => setChecks(event.target.value)} placeholder="每行一项，使用 GitHub 中的完整检查名称" /><small>同一任务复用一个 PR。中心另上报 coordica/review，不增加一轮人工批准。</small><details><summary>连接与分支条件</summary><p>{delivery !== 'center' ? '主责 Runner 用本机独立 GitHub 授权执行交付；Center 仍需可核对 GitHub 状态。' : 'GitHub API 和 Git 凭据只配置在中心主机。'}目标分支须强制必需检查、保持最新并约束管理员，包含这里的 CI 和 coordica/review；允许 merge commit。平台不会自动修改 GitHub 权限。</p></details></div>}
    {!project.paused && <p className="muted">暂停项目后可修改。</p>}{stale && <p className="hold">项目版本已变化，请重新打开设置再核对。</p>}
    {mode === 'github' && <ExternalReviewSettings value={provider} change={setProvider} />}
    <div className="settings-row"><span>{project.publication?.mode === 'github' ? '当前：GitHub PR · ' + deliveryLabels[deliveryMode(project)] : '当前：Git 发布'}</span><button className="secondary" type="submit" disabled={action.busy || !project.paused || stale || !!sourceInvalid || deliveryInvalid}>保存发布方式</button></div><Feedback {...action} />
  </form></section>;
}
