import { render, screen, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { Node } from '../api.generated';
import { ApiClient } from '../api/client';
import { time } from '../components/ui';
import { centerSnapshot } from '../test/connectionInfo';
import { localTask, nodeSnapshot } from '../test/nodeSnapshot';
import { Tasks } from './Tasks';

const node = nodeSnapshot.node;
const capability = { ...node.capabilities![0], tool: 'codex', installed: true, available: true };
const pinned = { ...localTask, state: 'draft', tool: 'codex', codex_pilot_node_id: node.id };
const other = { ...node, id: 'other', capabilities: [capability] };

it.each<[Node | undefined, string]>([
  [{ ...node, capabilities: [capability] }, '未验证任务工作区内的命令执行'],
  [{ ...node, capabilities: [{ ...capability, available: false }] }, '版本探测尚未通过'],
  [{ ...node, capabilities: [{ ...capability, available: false, installed: false }] }, '未确认 Codex 可执行文件可用'],
  [node, '未报告 Codex 探测结果'],
  [{ ...node, revoked: true, capabilities: [capability] }, '配对已撤销'],
  [undefined, '没有该 Runner 的报告'],
])('uses only the pinned Runner report for %j', (selected, expected) => {
  const client = new ApiClient('fixture');
  const write = vi.spyOn(client, 'write');
  render(<Tasks snapshot={{ ...centerSnapshot, tasks: [pinned], nodes: selected ? [other, selected] : [other], runs: [] }}
    client={client} refresh={() => undefined} />);
  const evidence = within(screen.getByRole('region', { name: '批准前核对' }));
  expect(evidence.getByText(expected, { exact: false })).toBeTruthy();
  const link = evidence.queryByRole('link', { name: '查看该主机的 Agent 报告' });
  expect(link?.getAttribute('href')).toBe(selected ? `#agents?nodeFilter=${encodeURIComponent(node.id)}` : undefined);
  expect(write).not.toHaveBeenCalled();
});

it.each([
  ['pinned Codex', pinned, true],
  ['unpinned Codex', { ...pinned, codex_pilot_node_id: undefined }, true],
  ['another tool', { ...pinned, tool: 'dsh', codex_pilot_node_id: undefined }, false],
  ['already approved', { ...pinned, state: 'ready', approved_version: pinned.version }, false],
] as const)('clarifies the task approval boundary for %s', (_name, task, describesApproval) => {
  const client = new ApiClient('fixture');
  const write = vi.spyOn(client, 'write');
  render(<Tasks snapshot={{ ...centerSnapshot, tasks: [task], nodes: [other, node], runs: [] }}
    client={client} refresh={() => undefined} />);
  const hint = screen.queryByText('此处仅授权 Runner 启动任务。工作台无法处理 Codex 命令审批。');
  const approve = screen.queryByRole('button', { name: '批准执行' });
  if (describesApproval) {
    expect(hint?.id).toBeTruthy();
    expect(approve?.getAttribute('aria-describedby')).toBe(hint?.id);
  } else {
    expect(hint).toBeNull();
    expect(approve?.hasAttribute('aria-describedby')).not.toBe(true);
  }
  expect(write).not.toHaveBeenCalled();
});

it('shows the pinned Runner’s last report without inferring connectivity or dispatch', () => {
  const selected = { ...node, last_seen: '2026-10-11T05:00:00Z', capabilities: [capability] };
  const another = { ...other, last_seen: '2026-10-11T05:02:00Z' };
  const client = new ApiClient('fixture');
  const snapshot = { ...centerSnapshot, tasks: [pinned], nodes: [another, selected], runs: [] };
  const view = render(<Tasks snapshot={snapshot} client={client} refresh={() => undefined} />);
  const evidence = within(screen.getByRole('region', { name: '批准前核对' }));
  const status = '当前是否在线和能否领取仍待确认。';
  const report = `最近上报：${time(selected.last_seen)}。${status}`;
  expect(evidence.getByText(report)).toBeTruthy();
  expect(evidence.queryByText(`最近上报：${time(another.last_seen)}。${status}`)).toBeNull();

  view.rerender(<Tasks snapshot={snapshot} client={client} refresh={() => undefined} snapshotStale />);
  expect(evidence.getByText(`中心状态未刷新。${report}`)).toBeTruthy();

  const returned = { ...selected, last_seen: '2026-10-11T05:03:00Z' };
  view.rerender(<Tasks snapshot={{ ...snapshot, nodes: [another, returned] }} client={client} refresh={() => undefined} />);
  expect(evidence.getByText(`最近上报：${time(returned.last_seen)}。${status}`)).toBeTruthy();
  expect(evidence.queryByText(report)).toBeNull();
});

it('keeps reports and settings tied to the draft tool and the exact paired Runner', () => {
  const task = { ...localTask, state: 'draft', tool: 'claude' };
  const a: Node = { ...node, id: 'node_a', name: 'Runner A', scheduling_configured: true,
    capabilities: [capability, { ...capability, tool: 'claude', available: false }],
    tools: [{ tool: 'codex', enabled: true, implement: true, review: false }] };
  const b: Node = { ...a, id: 'node_b', name: 'Runner B', capabilities: [capability] };
  const snapshot = { ...centerSnapshot, tasks: [task], nodes: [a, b] };
  const client = new ApiClient('fixture');
  const write = vi.spyOn(client, 'write');
  const view = render(<Tasks snapshot={snapshot} client={client} refresh={() => undefined} />);

  const reports = within(screen.getByRole('list', { name: 'claude Runner 报告' }));
  expect(reports.getByText('版本探测未通过 · 未配置开发任务')).toBeTruthy();
  expect(reports.getByText('未上报此工具 · 未配置开发任务')).toBeTruthy();
  const aLink = reports.getByRole('link', { name: 'Runner A 的 claude 设置' });
  expect(aLink.getAttribute('href')).toBe('#agents?nodeFilter=node_a&id=node_a%2Fclaude&tool=claude');
  const bLink = reports.getByRole('link', { name: 'Runner B 的 Agent 报告' });
  expect(bLink.getAttribute('href')).toBe('#agents?nodeFilter=node_b&id=none');
  expect(reports.queryByText(/版本探测通过|已配置开发任务/)).toBeNull();

  view.rerender(<Tasks snapshot={snapshot} client={client} refresh={() => undefined} snapshotStale />);
  expect(screen.getByText('暂时无法核对 Runner 报告。')).toBeTruthy();
  expect(screen.queryByRole('list', { name: 'claude Runner 报告' })).toBeNull();
  expect(write).not.toHaveBeenCalled();
});
