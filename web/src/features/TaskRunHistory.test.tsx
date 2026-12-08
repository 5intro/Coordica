import { render, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import type { Event } from '../api.generated';
import { centerSnapshot } from '../test/connectionInfo';
import { localRun, localTask, nodeSnapshot } from '../test/nodeSnapshot';
import { TaskRunHistory } from './TaskRunHistory';

const run = { ...localRun, tool: 'codex' };
const approval: Event = { object_id: localTask.id, actor: 'owner', kind: 'task.approve',
  time: '2026-10-11T05:00:00.250Z', sequence: 10, detail: '' };
const claim: Event = { object_id: run.id, actor: run.node_id, kind: 'run.claimed',
  time: '2026-10-11T05:00:02.750Z', sequence: 12, detail: 'implement:codex' };
const state = { ...centerSnapshot, nodes: [nodeSnapshot.node] };

it('shows a first claim as pending only for an approved task with no assignment in any generation', () => {
  const task = { ...localTask, state: 'ready', current_run_id: '', generation: 0 };
  const props = { task, snapshot: { ...state, events: [approval] }, runs: [], approvedAfterGoalChange: false };
  const view = render(<TaskRunHistory {...props} />);
  expect(screen.getByText(/已批准，尚未领取/)).toBeTruthy();
  expect(view.container.querySelector('time')?.dateTime).toBe(approval.time);
  const pinned = { ...task, tool: 'codex', codex_pilot_node_id: nodeSnapshot.node.id };
  view.rerender(<TaskRunHistory {...props} task={pinned} />);
  expect(screen.getByText(new RegExp(`等待指定节点 ${nodeSnapshot.node.name} 领取`))).toBeTruthy();
  view.rerender(<TaskRunHistory {...props} task={pinned} snapshot={{ ...props.snapshot, nodes: [] }} />);
  expect(screen.getByText(new RegExp(`等待指定节点 ${pinned.codex_pilot_node_id} 领取`))).toBeTruthy();
  view.rerender(<TaskRunHistory {...props} task={{ ...pinned, hold_reason: 'paused' }} />);
  expect(screen.getByText(/已批准，尚未领取/)).toBeTruthy();
  expect(screen.queryByText(/等待指定节点/)).toBeNull();
  view.rerender(<TaskRunHistory {...props} task={{ ...task, generation: 1 }} />);
  expect(screen.queryByText(/尚未领取/)).toBeNull();
});

it.each([
  ['implement:codex', '普通领取，未记录节点间的排序理由'],
  ['implement:codex; reason=owner_selected_runner', 'Owner 指定节点'],
  ['implement:codex; reason=new_policy', '领取方式未识别'],
])('reports the recorded route for %s and times the first claim on the Center clock', (detail, reason) => {
  const events = [{ ...approval, sequence: 13, time: '2026-10-11T06:00:00Z' },
    { ...claim, detail }, { ...approval, object_id: 'other-task', sequence: 11 }, approval];
  const view = render(<TaskRunHistory task={localTask} runs={[run]} snapshot={{ ...state, events }} approvedAfterGoalChange={false} />);
  const group = screen.getByRole('group', { name: '实现领取记录' });
  expect(group.textContent).toContain(nodeSnapshot.node.name + ' 已领取 · ' + reason);
  expect(group.textContent).toContain('批准至首次领取约 2.5 秒');
  expect([...view.container.querySelectorAll('time')].map((item) => item.dateTime)).toEqual([claim.time, approval.time]);
});

it.each([
  { scenario: 'missing', records: [] },
  { scenario: 'another node', records: [{ ...claim, actor: 'another-node' }] },
  { scenario: 'another Run', records: [{ ...claim, object_id: 'another-run' }] },
  { scenario: 'duplicate', records: [claim, claim] },
])(
  'withholds a route when the claim evidence is $scenario', ({ records }) => {
    render(<TaskRunHistory task={{ ...localTask, codex_pilot_node_id: run.node_id }} runs={[run]}
      snapshot={{ ...state, events: [approval, ...records] }} approvedAfterGoalChange={false} />);
    expect(screen.getByText(/快照缺少可核对的领取记录/)).toBeTruthy();
    expect(screen.queryByRole('group', { name: '实现领取记录' })).toBeNull();
  },
);

it.each([
  { evidence: 'evicted', approvals: [] },
  { evidence: 'clock moved backwards', approvals: [{ ...approval, time: '2026-10-11T06:00:00Z' }] },
])('shows the route without a duration when approval timing is unusable ($evidence)', ({ approvals }) => {
  render(<TaskRunHistory task={localTask} runs={[run]}
    snapshot={{ ...state, events: [claim, ...approvals] }} approvedAfterGoalChange={false} />);
  expect(screen.getByText(/普通领取/)).toBeTruthy();
  expect(screen.queryByText(/批准至首次领取/)).toBeNull();
});

it('keeps a later claim visible without timing it from the original approval', () => {
  render(<TaskRunHistory task={localTask} runs={[{ ...run, generation: 2 }]}
    snapshot={{ ...state, events: [claim, approval] }} approvedAfterGoalChange={false} />);
  expect(screen.getByText(/第 2 代/)).toBeTruthy();
  expect(screen.queryByText(/批准至首次领取/)).toBeNull();
});
