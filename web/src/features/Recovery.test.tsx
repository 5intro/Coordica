import { emptyPhaseB } from '../test/phaseB';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { Project, Run, Snapshot, Task } from '../api.generated';
import { ApiClient } from '../api/client';
import { Tasks } from './Tasks';
import { Runs } from './Runs';
import { Settings } from './Settings';
import { BudgetEditor } from './Recovery';

const task: Task = { baseline_version: 1, baseline_digest: 'fixture', goal_version: 0, goal_authorization_version: 0,
  id: 'task-1', version: 7, title: '恢复测试', description: '目标', acceptance: '验收', requirement_ids: null,
  dependencies: null, allowed_paths: ['src/**'], hot_resources: null, tool: 'codex', state: 'ready',
  hold_reason: 'budget', approved_version: 2, authorization_version: 1, generation: 1,
  budget_seconds: 14400, used_seconds: 3600, reserved_seconds: 0, max_run_seconds: 3600,
  max_repairs: 2, max_retries: 2, repairs: 1, retries: 1, current_run_id: '', current_candidate_id: '', created_at: '',
};
const run: Run = { baseline_version: 1, baseline_digest: 'fixture', goal_version: 0, goal_authorization_version: 0,
  id: 'run-1', version: 3, task_id: task.id, node_id: 'node-1', kind: 'implement', tool: 'codex', state: 'lost',
  generation: 1, authorization_version: 1, policy_version: 1, lease_until: '', deadline: '', grant_seconds: 3600,
  elapsed_seconds: 3600, base: '', head: '', candidate_id: '', session_id: '', detail: '连接中断', quiescent: false, started_at: '',
};
const initial: Snapshot = { ...emptyPhaseB, api_version: 'v1', project: null, tasks: [task], requirements: null, runs: [run], candidates: null, nodes: null, events: null };

describe('explicit recovery actions', () => {
  it('shows cumulative project statistics without lifetime allowance controls', () => {
    const project: Project = { id: 'project', version: 3, name: 'Coordica', repository_url: '/tmp/repo', target_branch: 'main', paused: false, total_budget_seconds: 1, used_seconds: 3600, reserved_seconds: 30, protected_paths: null, checks: null, policy_version: 1, created_at: '' };
    const client = new ApiClient('token');
    render(<Settings section="control" project={project} client={client} refresh={() => undefined} />);
    expect(screen.getByText('累计活动')).toBeTruthy();
    expect(screen.getByText(/已使用 1 小时 · 预留 30 秒/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: '调整项目预算' })).toBeNull();
  });

  it('keeps the budget version originally reviewed when polling changes the task', async () => {
    const client = new ApiClient('token');
    const write = vi.spyOn(client, 'write').mockResolvedValue(task);
    const view = render(<Tasks snapshot={initial} client={client} refresh={() => undefined} />);
    fireEvent.click(screen.getByRole('button', { name: '调整预算' }));
    fireEvent.change(screen.getByLabelText('任务累计预算（小时）'), { target: { value: '5' } });
    fireEvent.change(screen.getByLabelText('预算调整理由'), { target: { value: '追加有限修复时间' } });
    view.rerender(<Tasks snapshot={{ ...initial, tasks: [{ ...task, version: 8, used_seconds: 4000 }] }} client={client} refresh={() => undefined} />);
    fireEvent.click(screen.getByRole('button', { name: '批准预算调整' }));
    await waitFor(() => expect(write).toHaveBeenCalledWith('/tasks/task-1/budget', { expected_version: 7, budget_seconds: 18000, reason: '追加有限修复时间' }));
  });

  it.each([false, true])('preserves an unlimited migrated task with recorded usage when time enforcement is %s', async (enforce) => {
    const migrated = { ...task, budget_seconds: 0, max_repairs: 0, repairs: 0, hold_reason: 'human_decision' };
    const client = new ApiClient('token');
    const write = vi.spyOn(client, 'write').mockResolvedValue({ ...migrated, max_repairs: 1, version: 8 });
    render(<Tasks snapshot={{ ...initial, tasks: [migrated], runs: [], automation: { ...initial.automation, enforce_time_limits: enforce } }} client={client} refresh={() => undefined} />);
    fireEvent.click(screen.getByRole('button', { name: '调整预算' }));
    expect((screen.getByLabelText('任务累计预算（小时）') as HTMLInputElement).value).toBe('0');
    expect(screen.queryByLabelText('明确解除已有累计时限（设为 0）')).toBeNull();
    fireEvent.change(screen.getByLabelText('修复轮数上限'), { target: { value: '1' } });
    fireEvent.change(screen.getByLabelText('预算调整理由'), { target: { value: '仅允许一次原机返修' } });
    const comparison = screen.getByLabelText('预算变更对比');
    expect(comparison.textContent).toContain('未设累计时限（0 秒） · 保留');
    expect(comparison.textContent).toContain('0 → 1');
    expect(comparison.textContent).toContain('2 · 保留');
    expect(screen.getByText(/不更改计时开关/)).toBeTruthy();
    expect(screen.getByText(/批准后仍需显式恢复/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '批准预算调整' }));
    await waitFor(() => expect(write).toHaveBeenCalledWith('/tasks/task-1/budget', { expected_version: 7, max_repairs: 1, reason: '仅允许一次原机返修' }));
    expect(write).toHaveBeenCalledTimes(1);
  });

  it('requires separate explicit confirmation before removing a positive cumulative limit', async () => {
    const client = new ApiClient('token');
    const write = vi.spyOn(client, 'write').mockResolvedValue(task);
    render(<BudgetEditor task={task} client={client} refresh={() => undefined} onClose={() => undefined} />);
    fireEvent.change(screen.getByLabelText('预算调整理由'), { target: { value: '明确解除时限' } });
    fireEvent.change(screen.getByLabelText('任务累计预算（小时）'), { target: { value: '0' } });
    expect(screen.getByText(/仅输入 0 不会解除时限/)).toBeTruthy();
    const button = screen.getByRole('button', { name: '批准预算调整' }) as HTMLButtonElement;
    expect(button.disabled).toBe(true);
    fireEvent.click(button);
    expect(write).not.toHaveBeenCalled();
    fireEvent.click(screen.getByLabelText('明确解除已有累计时限（设为 0）'));
    expect(button.disabled).toBe(false);
    expect(screen.getByLabelText('预算变更对比').textContent).toContain('14400 秒） → 未设累计时限（0 秒）');
    fireEvent.click(button);
    await waitFor(() => expect(write).toHaveBeenCalledWith('/tasks/task-1/budget', { expected_version: 7, budget_seconds: 0, clear_time_limit: true, reason: '明确解除时限' }));
    expect(write).toHaveBeenCalledTimes(1);
  });

  it('keeps an exhausted positive time limit when only the repair cap changes', async () => {
    const exhausted = { ...task, budget_seconds: 3599, used_seconds: 3600, max_repairs: 1 };
    const client = new ApiClient('token');
    const write = vi.spyOn(client, 'write').mockResolvedValue(exhausted);
    render(<BudgetEditor task={exhausted} client={client} refresh={() => undefined} onClose={() => undefined} />);
    fireEvent.change(screen.getByLabelText('预算调整理由'), { target: { value: '仅改变次数，不能自动延长时长' } });
    fireEvent.change(screen.getByLabelText('修复轮数上限'), { target: { value: '2' } });
    expect(screen.getByLabelText('预算变更对比').textContent).toContain('3599 秒） · 保留');
    fireEvent.click(screen.getByRole('button', { name: '批准预算调整' }));
    await waitFor(() => expect(write).toHaveBeenCalledWith('/tasks/task-1/budget', { expected_version: 7, max_repairs: 2, reason: '仅改变次数，不能自动延长时长' }));
    expect(write).toHaveBeenCalledTimes(1);
  });

  it('does not submit unchanged or below-consumed limits and an unchecked clear never leaks', async () => {
    const client = new ApiClient('token');
    const write = vi.spyOn(client, 'write').mockResolvedValue(task);
    render(<BudgetEditor task={task} client={client} refresh={() => undefined} onClose={() => undefined} />);
    const button = screen.getByRole('button', { name: '批准预算调整' }) as HTMLButtonElement;
    fireEvent.change(screen.getByLabelText('预算调整理由'), { target: { value: '修复次数' } });
    expect(button.disabled).toBe(true);
    fireEvent.change(screen.getByLabelText('修复轮数上限'), { target: { value: '0' } });
    expect(button.disabled).toBe(true);
    expect(screen.getByText(/不得小于已用次数/)).toBeTruthy();
    fireEvent.change(screen.getByLabelText('修复轮数上限'), { target: { value: '3' } });
    expect(button.disabled).toBe(false);
    const clear = screen.getByLabelText('明确解除已有累计时限（设为 0）');
    fireEvent.click(clear);
    fireEvent.click(clear);
    fireEvent.click(button);
    await waitFor(() => expect(write).toHaveBeenCalledWith('/tasks/task-1/budget', { expected_version: 7, max_repairs: 3, reason: '修复次数' }));
    expect(write).toHaveBeenCalledTimes(1);
  });

  it('retains the reviewed version on conflict during candidate recovery and does not resume', async () => {
    const waiting = { ...task, budget_seconds: 0, current_candidate_id: 'candidate-fixed', state: 'awaiting_integration' as const, hold_reason: 'human_decision' };
    const client = new ApiClient('token');
    const write = vi.spyOn(client, 'write').mockRejectedValue(new Error('任务版本已变化，请重新核对'));
    const close = vi.fn();
    const view = render(<BudgetEditor task={waiting} client={client} refresh={() => undefined} onClose={close} />);
    fireEvent.change(screen.getByLabelText('修复轮数上限'), { target: { value: '3' } });
    fireEvent.change(screen.getByLabelText('预算调整理由'), { target: { value: '保留固定候选' } });
    view.rerender(<BudgetEditor task={{ ...waiting, version: 8, current_candidate_id: 'candidate-new' }} client={client} refresh={() => undefined} onClose={close} />);
    fireEvent.click(screen.getByRole('button', { name: '批准预算调整' }));
    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('任务版本已变化'));
    expect(screen.getByText('调整预算 · 契约 v7')).toBeTruthy();
    expect(write).toHaveBeenCalledWith('/tasks/task-1/budget', { expected_version: 7, max_repairs: 3, reason: '保留固定候选' });
    expect(write).toHaveBeenCalledTimes(1);
    expect(close).not.toHaveBeenCalled();
  });

  it('submits actual evidence against the originally displayed lost run version', async () => {
    const client = new ApiClient('token');
    const write = vi.spyOn(client, 'write').mockResolvedValue({ ...run, quiescent: true, state: 'stopped' });
    const view = render(<Runs snapshot={initial} client={client} refresh={() => undefined} />);
    expect(screen.getByText('未确认静止')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '填写停止证据' }));
    expect(write).not.toHaveBeenCalled();
    fireEvent.change(screen.getByLabelText(/实际检查证据/), { target: { value: '已在执行电脑检查进程树，全部退出' } });
    view.rerender(<Runs snapshot={{ ...initial, runs: [{ ...run, version: 4, quiescent: true }] }} client={client} refresh={() => undefined} />);
    fireEvent.click(screen.getByRole('button', { name: '记录已停止证据' }));
    await waitFor(() => expect(write).toHaveBeenCalledWith('/runs/run-1/confirm-stopped', { expected_version: 3, evidence: '已在执行电脑检查进程树，全部退出' }));
    expect(screen.getByText('已确认静止')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '填写停止证据' })).toBeNull();
  });

  it('leaves missing exact Run links unresolved and marks only the requested row when present', () => {
    const client = new ApiClient('token');
    const view = render(<Runs snapshot={initial} client={client} refresh={() => undefined} initialId="missing" />);
    expect(screen.getByText('此 Run 未出现在当前记录中。')).toBeTruthy();
    expect(view.container.querySelector('tr[aria-current]')).toBeNull();
    view.rerender(<Runs snapshot={initial} client={client} refresh={() => undefined} initialId={run.id} />);
    expect(screen.queryByText('此 Run 未出现在当前记录中。')).toBeNull();
    expect(view.container.querySelector('tr[aria-current=true]')?.textContent).toContain(run.id);
  });
});

describe('explicit Owner task budget limits', () => {
  it('allows a finite six-repair amendment, reports used and remaining; rejects the upper bound overflow', async () => {
    const client = new ApiClient('fixture');
    const write = vi.spyOn(client, 'write').mockResolvedValue(task);
    render(<BudgetEditor task={task} client={client} refresh={() => undefined} onClose={() => undefined} />);
    const input = screen.getByLabelText('修复轮数上限') as HTMLInputElement;
    const button = screen.getByRole('button', {name:'批准预算调整'}) as HTMLButtonElement;
    fireEvent.change(screen.getByLabelText('预算调整理由'), {target:{value:'Owner 单独批准'}});
    fireEvent.change(input, {target:{value:'101'}});
    expect(button.disabled).toBe(true);
    fireEvent.change(input, {target:{value:'6'}});
    expect(button.disabled).toBe(false);
    expect(screen.getByLabelText('预算变更对比').textContent).toContain('已用 1 / 剩余 5');
    fireEvent.click(button);
    await waitFor(() => expect(write).toHaveBeenCalledWith('/tasks/task-1/budget', {expected_version:7,max_repairs:6,reason:'Owner 单独批准'}));
  });

  it('keeps trial single-run repair and retry at zero', () => {
    const pilot = {...task, codex_pilot_node_id:'fixture', max_repairs:0, repairs:0, max_retries:0, retries:0};
    render(<BudgetEditor task={pilot} client={new ApiClient('fixture')} refresh={() => undefined} onClose={() => undefined} />);
    expect((screen.getByLabelText('修复轮数上限') as HTMLInputElement).disabled).toBe(true);
    expect((screen.getByLabelText('瞬态重试次数上限') as HTMLInputElement).disabled).toBe(true);
    expect(screen.getByText(/无扩额权限/)).toBeTruthy();
  });
});
