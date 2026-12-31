import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { App } from '../App';
import { ApiError } from '../api/client';
import { LocalClient } from '../api/localClient';
import type { NodeSnapshot } from '../api.generated';
import { localTask, localRun, nodeSnapshot } from '../test/nodeSnapshot';
import { RunnerWorkspace } from './RunnerWorkspace';
import { boundQueue, runnerTaskStatus } from './runnerState';

afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); });

const assigned = { ...localTask, id: 'task_assigned', title: '本机待办', state: 'ready',
  work_share_id: 'share', assigned_node_id: nodeSnapshot.node.id, current_run_id: '', generation: 0 };
const ready = { ...nodeSnapshot, assigned_task_ids: [assigned.id], tasks: [localTask, assigned],
  workbench: { reviews: [], documents: [], tests: [] } };
const click = (name: string | RegExp) => fireEvent.click(screen.getByRole('button', { name }));
const refresh = () => click('刷新 ↻');
function start(state: NodeSnapshot) {
  const client = new LocalClient();
  const read = vi.spyOn(client, 'snapshot').mockResolvedValue(state);
  const post = vi.spyOn(client, 'submitRequirement');
  render(<RunnerWorkspace client={client} />);
  return { read, post };
}

it('retries the local entry and node read automatically, without falling back to Owner or writing', async () => {
  vi.useFakeTimers();
  const info = vi.spyOn(LocalClient.prototype, 'info').mockRejectedValueOnce(new Error('本机服务未就绪')).mockResolvedValue({ mode: 'runner' });
  const read = vi.spyOn(LocalClient.prototype, 'snapshot').mockRejectedValueOnce(new ApiError('center_unavailable', '中心离线', 502))
    .mockResolvedValue(ready);
  const fetch = vi.fn();
  vi.stubGlobal('fetch', fetch);
  await act(async () => { render(<App />); });
  expect(screen.getByText('本机服务未就绪')).toBeTruthy();
  await act(() => vi.advanceTimersByTimeAsync(3000));
  expect(screen.getByText('中心离线')).toBeTruthy();
  expect(screen.queryByLabelText('Owner token')).toBeNull();
  await act(() => vi.advanceTimersByTimeAsync(3000));
  expect(screen.getByText(assigned.title)).toBeTruthy();
  expect(info).toHaveBeenCalledTimes(2);
  expect(read).toHaveBeenCalledTimes(2);
  expect(fetch).not.toHaveBeenCalled();
});

it('keeps assigned work separate from Run evidence, holds and draft or already claimed tasks', () => {
  expect(boundQueue(ready)).toEqual([assigned]);
  for (const patch of [{ state: 'draft' }, { state: 'cancelled' }, { generation: 1 }, { approved_version: 0 },
    { current_candidate_id: 'candidate' }, { current_run_id: 'run' }]) {
    expect(boundQueue({ ...ready, tasks: [{ ...assigned, ...patch }] })).toEqual([]);
  }
  expect(boundQueue({ ...ready, assigned_task_ids: [] })).toEqual([]);
  expect(boundQueue({ ...ready, runs: [{ ...localRun, task_id: assigned.id }] })).toEqual([]);
  expect(runnerTaskStatus(localTask, ready, false)).toBe('已领取 · 执行待核对');
  expect(runnerTaskStatus(localTask, { ...ready, runs: [{ ...localRun, generation: 2 }] }, false)).toBe('当前执行待核对');
  expect(runnerTaskStatus(assigned, ready, true)).toContain('待核对');
  expect(runnerTaskStatus(assigned, { ...ready, project_paused: true }, false)).toContain('恢复项目');
  expect(runnerTaskStatus({ ...assigned, dispatch_wait_reason: 'node_delivery_unavailable' }, ready, false)).toContain('缺少');
});

it('prefills by task ID, holds the draft after reassignment and never silently submits it unlinked', async () => {
  const { read, post } = start(ready);
  await screen.findByText('已绑定 · 待领取');
  click(/本机待办/);
  click('关联此任务提需求');
  expect(screen.getByLabelText('关联本机任务')).toHaveProperty('value', assigned.id);
  fireEvent.change(screen.getByLabelText('需求标题'), { target: { value: '关联需求' } });
  fireEvent.change(screen.getByLabelText('原始需求与成功条件'), { target: { value: '保留正文' } });
  read.mockResolvedValue({ ...ready, assigned_task_ids: [], tasks: [localTask] });
  refresh();
  await screen.findByText(/请重新选择或明确取消关联/);
  expect(screen.getByRole('button', { name: '提交到中心' })).toHaveProperty('disabled', true);
  fireEvent.submit(screen.getByLabelText('需求标题').closest('form')!);
  expect(post).not.toHaveBeenCalled();
  fireEvent.change(screen.getByLabelText('关联本机任务'), { target: { value: localTask.id } });
  post.mockResolvedValue({ id: 'req_link', title: '关联需求', body: '保留正文', version: 1,
    created_at: localRun.started_at, source_node_id: ready.node.id, related_task_id: localTask.id });
  click('提交到中心');
  await screen.findByText('req_link');
  expect(post).toHaveBeenCalledExactlyOnceWith({ title: '关联需求', body: '保留正文', related_task_id: localTask.id }, ready.node.id);
});

it('accepts P2 history and plain submissions, suppresses unavailable associations and distinguishes a missing project', async () => {
  const { read } = start(nodeSnapshot);
  await screen.findByText(localTask.title);
  click('任务池');
  expect(screen.getByText(/兼容模式/)).toBeTruthy();
  click('向 Leader 提要求');
  expect(screen.queryByLabelText('关联本机任务')).toBeNull();
  expect(screen.getByRole('button', { name: '提交到中心' })).toHaveProperty('disabled', false);
  click('测试中心');
  expect(screen.getByText('此中心版本未提供详情')).toBeTruthy();
  read.mockResolvedValue({ ...nodeSnapshot, project_name: '' });
  refresh();
  await screen.findByText('请联系 Owner 在中心完成项目设置。');
  expect(screen.queryByText('此中心版本未提供详情')).toBeNull();
  click('新需求');
  expect(screen.getByRole('button', { name: '提交到中心' })).toHaveProperty('disabled', true);
});

it.each([401, 403])('clears the previous node, its private draft and its Dock on HTTP %i, even if the next poll is offline', async status => {
  const { read } = start(ready);
  await screen.findByText(assigned.title);
  click('新需求');
  fireEvent.change(screen.getByLabelText('需求标题'), { target: { value: '节点草稿' } });
  read.mockRejectedValueOnce(new ApiError('request_rejected', '访问被拒绝', status)).mockRejectedValueOnce(new Error('随后离线'));
  refresh();
  await screen.findByText('本机无权读取中心记录');
  expect(screen.queryByRole('navigation')).toBeNull();
  expect(screen.queryByDisplayValue('节点草稿')).toBeNull();
  refresh();
  await screen.findByText('随后离线');
  expect(screen.queryByText(ready.node.name)).toBeNull();
  refresh();
  await screen.findByText(assigned.title);
  click('新需求');
  expect(screen.getByLabelText('需求标题')).toHaveProperty('value', '');
});

it('pins same-title reviews and test receipts by candidate, and does not transfer selection on removal', async () => {
  const reviews = ['first', 'second'].map(id => ({ id, task_id: localTask.id, commit: 'fixed-' + id, state: 'reviewing' }));
  const tests = reviews.map(({ id, task_id, commit }, i) => ({ id, task_id, commit, passed: i, failed: 1 }));
  const { read } = start({ ...ready, workbench: { ...ready.workbench, reviews, tests } });
  await screen.findByText(assigned.title);
  click('审查池');
  const search = screen.getByLabelText('筛选本机记录');
  fireEvent.change(search, { target: { value: 'fixed' } });
  expect(screen.getByText('fixed-second')).toBeTruthy();
  read.mockResolvedValue({ ...ready, workbench: { ...ready.workbench, reviews: reviews.slice(0, 1), tests: tests.slice(0, 1) } });
  refresh();
  await screen.findByText(/所选记录已不可用/);
  fireEvent.change(search, { target: { value: 'first' } });
  click('查看此候选的测试回执');
  const detail = within(screen.getByRole('complementary', { name: '本机记录详情' }));
  expect(detail.getByText('fixed-first')).toBeTruthy();
  expect(detail.getByText('0 项通过 · 1 项失败')).toBeTruthy();
  read.mockResolvedValue({ ...ready, workbench: { ...ready.workbench, reviews, tests: tests.slice(1) } });
  refresh();
  await screen.findByText(/所选记录已不可用/);
  expect(screen.queryByText('fixed-first')).toBeNull();
  expect(screen.queryByRole('button', { name: /此候选/ })).toBeNull();
});

it('shows unconfirmed stops and read-only Agent choices separately from capability reports', async () => {
  const { post } = start({ ...ready, runs: [{ ...localRun, state: 'failed', quiescent: false }],
    node: { ...ready.node, scheduling_configured: true, tools: [
      { tool: 'dsh', enabled: true, implement: true, review: false, model: 'fixture-a', reasoning_effort: 'high' },
      { tool: 'other', enabled: false, implement: false, review: false },
    ] } });
  await screen.findByText(assigned.title);
  click('阻断池');
  expect(screen.getByText('原执行尚未确认停止')).toBeTruthy();
  click('Agent 管理');
  expect(screen.getByText('模型 · fixture-a')).toBeTruthy();
  expect(screen.getByText('思考强度 · high')).toBeTruthy();
  expect(screen.getByText('调度权限 · 开发')).toBeTruthy();
  expect(screen.getByText('未收到工具报告')).toBeTruthy();
  expect(screen.queryByRole('button', { name: /保存|批准|撤销|派发/ })).toBeNull();
  expect(post).not.toHaveBeenCalled();
});
