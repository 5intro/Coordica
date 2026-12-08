import { render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ApiClient } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { localRun, localTask } from '../test/nodeSnapshot';
import { Tasks } from './Tasks';

const explanation = '进程确认静止后，暂停任务仍保留已取得的排他资源。';
const paused = { ...localTask, hold_reason: 'paused', hot_resources: ['shared-machine'] };
const stopping = { ...localRun, state: 'cancel_requested' };
const stopped = { ...localRun, state: 'stopped', quiescent: true };

it('explains the pause rule with and without a stop receipt, and withholds it on a failed refresh', () => {
  const client = new ApiClient('fixture');
  const write = vi.spyOn(client, 'write');
  const props = { client, refresh: vi.fn() };
  const pending = { ...centerSnapshot, tasks: [paused], runs: [stopping] };
  const confirmed = { ...centerSnapshot, tasks: [{ ...paused, current_run_id: '' }], runs: [stopped] };
  const view = render(<Tasks snapshot={pending} {...props}/>);
  expect(screen.getByText(explanation)).toBeTruthy();

  view.rerender(<Tasks snapshot={confirmed} {...props}/>);
  expect(screen.getByText(explanation)).toBeTruthy();
  view.rerender(<Tasks snapshot={confirmed} snapshotStale {...props}/>);
  expect(screen.queryByText(explanation)).toBeNull();
  view.rerender(<Tasks snapshot={confirmed} {...props}/>);
  expect(screen.getByText(explanation)).toBeTruthy();
  expect(write).not.toHaveBeenCalled();
});

it.each([
  { task: { ...paused, hold_reason: '', state: 'ready', current_run_id: '' }, runs: [] },
  { task: { ...paused, state: 'cancelled' }, runs: [stopped] },
  { task: { ...paused, hot_resources: [] }, runs: [stopped] },
  { task: paused, runs: [{ ...stopped, task_id: 'other-task' }] },
])('withholds the pause note for an inapplicable task with state $task.state', ({ task, runs }) => {
  const snapshot = { ...centerSnapshot, tasks: [task], runs };
  render(<Tasks snapshot={snapshot} client={new ApiClient('fixture')} refresh={vi.fn()}/>);
  expect(screen.queryByText(explanation)).toBeNull();
});
