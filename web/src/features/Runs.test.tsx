import { fireEvent, render, screen, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ApiClient } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { localRun, localTask, nodeSnapshot } from '../test/nodeSnapshot';
import { Runs } from './Runs';
import { TaskRunHistory } from './TaskRunHistory';

it('focuses the linked Run disclosure and leaves focus alone when its stop receipt arrives', () => {
  const client = new ApiClient('fixture');
  const write = vi.spyOn(client, 'write');
  const target = { ...localRun, state: 'cancel_requested', quiescent: false };
  const other = { ...localRun, id: 'other-run' };
  const snapshot = { ...centerSnapshot, nodes: [nodeSnapshot.node], tasks: [localTask], runs: [other, target] };
  const props = { client, refresh: vi.fn(), initialId: target.id };
  const view = render(<Runs {...props} snapshot={snapshot} />);
  const table = screen.getByRole('table', { name: '执行活动' });
  const row = within(table).getByRole('row', { current: true });
  const disclosure = within(row).getByText('技术详情');
  expect(document.activeElement).toBe(disclosure);
  expect(within(row).getByText('未确认静止')).toBeTruthy();
  expect(within(row).queryByText('已确认静止')).toBeNull();

  fireEvent.click(disclosure);
  expect(disclosure.closest('details')?.open).toBe(true);
  expect(within(row).getByText(target.id)).toBeTruthy();
  const otherDisclosure = within(table).getAllByText('技术详情').find((item) => item !== disclosure);
  otherDisclosure?.focus();

  view.rerender(<Runs {...props} snapshot={{ ...snapshot, runs: [other, { ...target, state: 'stopped', quiescent: true }] }} />);
  expect(document.activeElement).toBe(otherDisclosure);
  expect(disclosure.closest('details')?.open).toBe(true);
  expect(within(row).getByText('已确认静止')).toBeTruthy();
  expect(within(row).queryByText('未确认静止')).toBeNull();
  expect(write).not.toHaveBeenCalled();
});

it.each(['codex', 'dsh', 'claude'])('uses only the %s Run’s own tool and observation', (tool) => {
  const client = new ApiClient('fixture');
  const task = { ...localTask, tool };
  const run = { ...localRun, tool };
  const snapshot = { ...centerSnapshot, tasks: [task], nodes: [nodeSnapshot.node],
    automation: { ...centerSnapshot.automation, development_tool: tool === 'dsh' ? 'codex' : 'dsh' } };
  function details(current: typeof run) {
    const state = { ...snapshot, runs: [current] };
    return <>
      <Runs snapshot={state} client={client} refresh={() => undefined} initialId={run.id} />
      <div aria-label="测试：原任务历史" role="region">
        <TaskRunHistory task={task} runs={[current]} snapshot={state} approvedAfterGoalChange={false} />
      </div>
    </>;
  }
  const view = render(details(run));
  const runRow = within(screen.getByRole('row', { current: true }));
  const history = within(screen.getByRole('region', { name: '测试：原任务历史' }));
  for (const place of [runRow, history]) {
    expect(place.getByText(`开发 · ${tool}`)).toBeTruthy();
    expect(place.getByText('已领取 · 执行待核对')).toBeTruthy();
    expect(place.queryByText('运行中')).toBeNull();
  }

  const progress = { state: 'activity_observed', checked_at: run.started_at,
    observation: { sequence: 1, tool_started: 1, tool_completed: 0, messages: 0, plans: 0 } };
  view.rerender(details({ ...run, progress }));
  for (const place of [runRow, history]) expect(place.getByText('运行中')).toBeTruthy();

  view.rerender(details({ ...run, progress, state: 'lost' }));
  for (const place of [runRow, history]) expect(place.getByText('失联')).toBeTruthy();
  expect(runRow.getByText('未确认静止')).toBeTruthy();

  view.rerender(details({ ...run, state: 'failed', quiescent: true }));
  for (const place of [runRow, history]) expect(place.getByText('失败')).toBeTruthy();
  expect(runRow.getByText('已确认静止')).toBeTruthy();

  view.rerender(details({ ...run, node_id: 'center', kind: 'validation', tool: 'checks' }));
  for (const place of [runRow, history]) {
    expect(place.getByText('运行中')).toBeTruthy();
    expect(place.queryByText('已领取 · 执行待核对')).toBeNull();
  }
});
