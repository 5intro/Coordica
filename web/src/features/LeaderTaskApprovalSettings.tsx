import { useState } from 'react';
import type { AutomationSettings } from '../api.generated';
import type { ApiClient } from '../api/client';
import { Feedback } from '../components/ui';
import { useAction } from '../hooks/useAction';

export type TaskApprovalSettings = AutomationSettings & { auto_approve_tasks?: boolean };

// This permission has its own Owner-only versioned endpoint. Never include a
// new choice in the ordinary automation draft, which may also be stale.
export function LeaderTaskApprovalSettings({ settings, client, refresh, stale, otherDraftDirty }: {
  settings: TaskApprovalSettings; client: ApiClient; refresh: () => void;
  stale: boolean; otherDraftDirty: boolean;
}) {
  const action = useAction(refresh);
  const supported = typeof settings.auto_approve_tasks === 'boolean';
  const enabled = settings.auto_approve_tasks === true;
  const [awaitingVersion, setAwaitingVersion] = useState<number>();
  const pending = awaitingVersion !== undefined && settings.version < awaitingVersion;
  const change = (next: boolean) => {
    if (!supported || stale || pending || action.busy || otherDraftDirty || next === enabled) return;
    const expectedVersion = settings.version;
    if (next && !window.confirm('授权 Leader 自动批准后续符合当前已授权目标、范围、预算和项目状态的任务？重大风险、未知条件和扩大授权仍需要 Owner 人工决定；此操作不会恢复调度。')) return;
    void action.execute(async () => {
      const saved = await client.write<TaskApprovalSettings>('/system/automation/task-approval',
        { expected_version: expectedVersion, enabled: next });
      if (!saved || saved.auto_approve_tasks !== next || !Number.isSafeInteger(saved.version) ||
        saved.version <= expectedVersion) {
        throw new Error('未取得可信的权限变更回执，请刷新并核对实际设置。');
      }
      setAwaitingVersion(saved.version);
    }, '权限变更已收到中心回执，请核对最新设置。');
  };
  return <section className="panel" aria-labelledby="leader-auto-approval">
    <h2 id="leader-auto-approval">Leader 任务自动批准</h2>
    <p>独立 Owner 权限，默认关闭。仅允许后续通过中心全部校验的 Leader 任务提案自动批准；风险或未知条件、扩大范围与重大决策仍需人工核对。已有草稿须经后续真实结构化评估，开启本身不会批准旧草稿；未绑定的新工作份额仍待 Owner 确认。</p>
    <div className="settings-row">
      <div><strong>当前权限</strong><small>{!supported ? '未报告此能力（旧版中心）' : enabled ? '已授权自动批准' : '关闭 · 人工批准'}{stale ? ' · 上次已知设置' : ''}</small></div>
      {supported && <button className="secondary" type="button" disabled={stale || pending || action.busy || otherDraftDirty}
        onClick={() => change(!enabled)}>{enabled ? '撤销自动批准权限' : '授权自动批准'}</button>}
    </div>
    {supported && enabled && !settings.enabled && <p className="muted">系统自动化已关闭；仅保存了权限，当前不会自动批准。</p>}
    {!supported && <p className="muted">中心尚未报告独立的任务批准权限，请更新中心后核对。不会利用普通自动化设置绕过此限制。</p>}
    {otherDraftDirty && <p className="muted">请先保存或重新载入其他系统设置，再单独修改自动批准权限。</p>}
    {(stale || pending) && <p role="status">等待中心最新状态；不会基于旧快照变更多余授权。</p>}
    <p>批准不等于派发。仍需满足节点归属、能力、依赖、授权与项目调度状态；不会自动恢复或扩大权限。</p>
    <p><a href="#tasks">到任务池核对待批准任务</a> · <a href="#audit">查看批准审计</a></p>
    <Feedback {...action} />
  </section>;
}
