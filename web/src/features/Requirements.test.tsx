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

it('puts the next Owner action before maintenance and offers a blank draft only for an unlinked, active Runner requirement', () => {
  const requirement: Requirement = { id: 'req_first', version: 1, title: 'Runner request', body: 'First task',
    source_node_id: 'node_first', created_at: '' };
  const props = { requirements: [requirement], client: new ApiClient('owner'), refresh: vi.fn() };
  const page = render(<Requirements {...props} />);
  const detail = within(screen.getByRole('complementary', { name: requirement.title }));
  const draft = detail.getByRole('link', { name: /打开新任务表单/ });
  expect(draft.getAttribute('href')).toBe('#tasks?id=new');
  const precedes = (first: Element, second: Element) => Boolean(first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING);
  expect(precedes(draft, detail.getByRole('button', { name: '撤回需求' }))).toBe(true);
  expect(precedes(detail.getByText(requirement.body), detail.getByText('技术详情'))).toBe(true);

  const task = { ...localTask, requirement_ids: [requirement.id] };
  page.rerender(<Requirements {...props} tasks={[task]} />);
  expect(detail.queryByRole('link', { name: /打开新任务表单/ })).toBeNull();
  expect(precedes(detail.getByRole('button', { name: task.title + ' →' }), detail.getByRole('button', { name: '修订需求' }))).toBe(true);
  page.rerender(<Requirements {...props} requirements={[{ ...requirement, state: 'withdrawn' }]} />);
  expect(detail.queryByRole('link', { name: /打开新任务表单/ })).toBeNull();
});

it('counts only this content revision and keeps historical work reachable without offering duplicate drafts', () => {
  const id = 'req_revised';
  const requirement: Requirement = { id, version: 9, content_revision: 2, title: 'Revised request',
    body: 'Current scope', source_node_id: 'node_first', created_at: '' };
  const prior = { ...localTask, id: 'task_previous', title: 'Previous delivery', requirement_ids: [id], state: 'integrated' };
  const navigate = vi.fn();
  const props = { requirements: [requirement], tasks: [prior], client: new ApiClient('owner'), refresh: vi.fn(), navigate };
  const page = render(<Requirements {...props} />);
  fireEvent.click(screen.getByRole('button', { name: '活动' }));
  const card = () => within(screen.getByRole('button', { name: requirement.title }));
  const detail = within(screen.getByRole('complementary', { name: requirement.title }));
  expect(card().getByText('0 / 0')).toBeTruthy();
  expect(detail.getByRole('heading', { name: '第 2 版关联任务 · 0' })).toBeTruthy();
  expect(detail.getByRole('link', { name: /打开新任务表单/ }).getAttribute('href')).toBe('#tasks?id=new');
  const history = detail.getByText('历史版本任务 · 1');
  expect(history.closest('details')?.open).toBe(false);
  fireEvent.click(history);
  fireEvent.click(detail.getByRole('button', { name: 'Previous delivery →', description: /第 1 版.*已集成/ }));
  expect(navigate).toHaveBeenCalledWith('tasks', prior.id);

  const pinned = { ...prior, id: 'task_second', title: 'Current result', requirement_revisions: { [id]: 2 } };
  const draft = { ...pinned, id: 'task_draft', title: 'Current draft', state: 'draft' };
  page.rerender(<Requirements {...props} tasks={[prior, pinned, draft]} />);
  expect(card().getByText('2 / 1')).toBeTruthy();
  expect(detail.queryByRole('link', { name: /打开新任务表单/ })).toBeNull();
  expect(detail.getAllByRole('button')[0].getAttribute('aria-label')).toBe('Current draft →');
  expect(detail.getByText('历史版本任务 · 1')).toBeTruthy();

  page.rerender(<Requirements {...props} requirements={[{ ...requirement, state: 'withdrawn', content_revision: 3 }]} tasks={[prior, draft]} />);
  fireEvent.click(screen.getByRole('button', { name: '历史' }));
  expect(card().getByText('0 / 0')).toBeTruthy();
  expect(detail.queryByRole('link', { name: /打开新任务表单/ })).toBeNull();
  expect(detail.getByText('历史版本任务 · 2')).toBeTruthy();
});


it.each(['exact', 'mismatch', 'unavailable'])('reads the exact linked revision or shows it as unavailable (%s)', async (mode) => {
  const current: Requirement = { id: 'req_source', version: 8, content_revision: 3, title: 'Current requirement',
    body: 'Current body', created_at: '' };
  const old: Requirement = { ...current, content_revision: 2, title: 'Old requirement', body: 'Confirmed source text' };
  const other: Requirement = { ...current, id: 'req_other', content_revision: 1, title: 'Other request', body: 'Other text' };
  const client = new ApiClient('owner');
  const read = vi.spyOn(client, 'read');
  if (mode === 'unavailable') read.mockRejectedValue(new Error('fixture unavailable'));
  else read.mockResolvedValue({ requirement: current, revisions: [{ requirement: mode === 'mismatch' ? { ...old, id: other.id } : old }] });
  const write = vi.spyOn(client, 'write');

  window.history.replaceState(null, '', '/#requirements?id=req_source&revision=2');
  try {
    render(<Requirements requirements={[current, other]} client={client} refresh={vi.fn()} />);
    expect(screen.getByRole('heading', { name: '需求记录 · 内容版本 v2' })).toBeTruthy();
    expect(await screen.findByText(mode === 'exact' ? 'Confirmed source text' : '无法核对所选需求版本。')).toBeTruthy();
    expect(read).toHaveBeenCalledWith('/requirements/req_source?before=3', expect.any(AbortSignal));
    expect(screen.queryByText(current.body)).toBeNull();
    expect(screen.queryByRole('button', { name: '修订需求' })).toBeNull();
    fireEvent.click(within(screen.getByRole('region', { name: '需求列表' })).getByRole('button', { name: other.title }));
    expect(window.location.hash).toBe('#requirements?id=req_other');
    expect(screen.getByText(other.body)).toBeTruthy();
    expect(write).not.toHaveBeenCalled();
  } finally {
    window.history.replaceState(null, '', '/');
  }
});
