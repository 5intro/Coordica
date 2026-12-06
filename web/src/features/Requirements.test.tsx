import { fireEvent, render, screen, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { Requirement } from '../api.generated';
import { ApiClient } from '../api/client';
import { localTask, localRun } from '../test/nodeSnapshot';
import { Requirements } from './Requirements';

it('renders distinct chat original/summary plus host provenance and filters/searches both', () => {
  const chat: Requirement = { id: 'req_chat', version: 1, title: 'Chat requirement', body: 'Old body', original_text: 'Original user statement', assistant_summary: 'Distinct assistant summary', source_node_id: 'node_host', source: { client_id: 'client_host', session_id: 'session_42', message_id: 'message_99' }, created_at: '' };
  const old: Requirement = { id: 'req_old', version: 1, title: 'Old center record', body: 'Legacy original body', created_at: '' };
  render(<Requirements requirements={[chat, old]} client={new ApiClient('owner')} refresh={vi.fn()} />);
  expect(screen.getByText('Original user statement')).toBeTruthy();
  expect(screen.getByText('Distinct assistant summary')).toBeTruthy();
  expect(screen.getAllByText(/client_host \/ session_42 \/ message_99/)).toBeTruthy();
  expect(screen.getByText(/来源：节点来源/)).toBeTruthy();
  const table = screen.getByRole('table');
  for (const value of ['Original user statement', 'Distinct assistant summary', 'session_42', 'message_99', 'node_host']) {
    fireEvent.change(screen.getByRole('searchbox'), { target: { value } });
    expect(within(table).getByText('Chat requirement')).toBeTruthy();
    expect(within(table).queryByText('Old center record')).toBeNull();
  }
  fireEvent.change(screen.getByRole('searchbox'), { target: { value: '' } });
  fireEvent.change(screen.getByLabelText('需求来源'), { target: { value: 'center' } });
  expect(within(table).queryByText('Chat requirement')).toBeNull();
  fireEvent.click(within(table).getByRole('button', { name: 'Old center record' }));
  expect(screen.getByText('Legacy original body')).toBeTruthy();
});

it('identifies a center-host chat requirement without a source node as chat provenance', () => {
  const requirement: Requirement = { id: 'req_center_chat', version: 1, title: 'Center chat input', body: 'Original from chat', assistant_summary: 'Assistant interpretation', source: { client_id: 'client_center', session_id: 'session_center', message_id: 'message_center' }, created_at: '' };
  render(<Requirements requirements={[requirement]} client={new ApiClient('owner')} refresh={vi.fn()} />);
  expect(screen.getAllByText(/client_center \/ session_center \/ message_center/)).toBeTruthy();
  expect(screen.getByText('Assistant interpretation')).toBeTruthy();
  fireEvent.change(screen.getByLabelText('需求来源'), { target: { value: 'center' } });
  expect(screen.queryByRole('table')).toBeNull();
  fireEvent.change(screen.getByLabelText('需求来源'), { target: { value: 'chat' } });
  expect(within(screen.getByRole('table')).getByRole('button', { name: 'Center chat input' })).toBeTruthy();
});

it('keeps withdrawn requirements in history and out of the active pool', () => {
  const requirements: Requirement[] = [{ id: 'req_a', version: 2, title: 'Withdrawn', body: 'Before', state: 'withdrawn', content_revision: 2, created_at: '' }, { id: 'req_b', version: 1, title: 'Active', body: 'After', created_at: '' }];
  render(<Requirements requirements={requirements} client={new ApiClient('owner')} refresh={vi.fn()} />);
  fireEvent.click(screen.getByRole('button', { name: '活动' }));
  expect(within(screen.getByRole('table')).queryByRole('button', { name: 'Withdrawn' })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: '历史' }));
  expect(within(screen.getByRole('table')).getByRole('button', { name: 'Withdrawn' })).toBeTruthy();
});

it('retains exactly one work history section as polled snapshots replace requirement objects', () => {
  const client = new ApiClient('owner');
  const requirement: Requirement = { id: 'req_poll', version: 1, title: 'Polled requirement', body: 'Unchanged', created_at: '' };
  const refresh = vi.fn();
  const view = render(<Requirements requirements={[requirement]} client={client} refresh={refresh} />);
  for (let version = 2; version < 6; version++) {
    view.rerender(<Requirements requirements={[{ ...requirement, version }]} client={client} refresh={refresh} />);
    expect(screen.getAllByText('工作记录')).toHaveLength(1);
  }
});

it('reads a linked pilot task from the current snapshot, including a confirmed stop after release', () => {
  const requirement: Requirement = { id: 'req_link', version: 1, title: 'Request', body: 'Test', created_at: '' };
  const task = { ...localTask, requirement_ids: [requirement.id], tool: 'codex', codex_pilot_node_id: localRun.node_id };
  const run = { ...localRun, tool: 'codex' };
  const props = { requirements: [requirement], client: new ApiClient('owner'), refresh: vi.fn() };
  const page = render(<Requirements {...props} tasks={[task]} runs={[run]} />);
  const row = (description?: RegExp) => screen.getByRole('button', { name: `${task.title} →`, description });
  expect(within(row()).getByText('执行中')).toBeTruthy();
  const held = { ...task, hold_reason: 'human_decision' };
  page.rerender(<Requirements {...props} tasks={[held]} runs={[{ ...run, state: 'cancel_requested' }]} />);
  expect(row(/正在停止.*未确认静止.*等待人工决策/)).toBeTruthy();
  const released = { ...held, current_run_id: '' };
  const stopped = { ...run, state: 'stopped', quiescent: true };
  page.unmount();
  const reopened = render(<Requirements {...props} tasks={[released]} runs={[stopped]} />);
  expect(row(/已停止.*等待人工决策/)).toBeTruthy();
  reopened.rerender(<Requirements {...props} tasks={[released]} runs={[]} />);
  expect(row(/执行状态待确认.*等待人工决策/)).toBeTruthy();
  expect(within(row()).queryByText('已停止')).toBeNull();
});
