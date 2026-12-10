import { render, screen, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { Node } from '../api.generated';
import { ApiClient } from '../api/client';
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
