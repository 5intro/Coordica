import { act, fireEvent, render, screen, within, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { LeaderActivityEvent, LeaderActivityPage, LeaderExecution, Snapshot } from '../../api.generated';
import type { LeaderBusinessView } from '../../api/leaderActivity';
import { ApiClient } from '../../api/client';
import { localTask } from '../../test/nodeSnapshot';
import { preparationSnapshot } from '../../test/preparation';
import { LeaderActivityPanel } from './LeaderActivityPanel';

const ref = { kind: 'planning', id: 'progress-run', generation: 2, input_version: 7 };
const head = { ref, version: 3, purpose: '', source_id: '', state: 'running', tree_stopped: false, settled: false };
const business: LeaderBusinessView = { summary: '正在评估已确认目标，等待中心核对方案', facts: [
  { kind: 'requirements', label: '关联需求', count: 1, object_kind: 'requirement', object_ids: ['req_1'] },
  { kind: 'tasks', label: '已登记任务', count: 3, object_kind: 'task', object_ids: ['task_1', 'missing_task'] },
  { kind: 'blockers', label: '待 Owner 决定', count: 1, object_kind: 'decision', object_ids: ['decision_1'] },
]};
const snapshot = { ...preparationSnapshot,
  requirements: [{ id: 'req_1', version: 1, title: '真实录入需求', body: 'PRIVATE_REQUIREMENT_BODY', created_at: '' }],
  tasks: [{ ...localTask, id: 'task_1', title: '已登记的任务标题', description: 'PRIVATE_TASK_BODY' }],
  decisions: [{ id: 'decision_1', status: 'open', version: 1, kind: 'scope', source_kind: 'task', source_id: 'task_1',
    source_version: 1, document_version: 7, authorization_version: 1, evidence: 'PRIVATE_DECISION_EVIDENCE', actions: [], resolution: '' }],
} as Snapshot;
function page(execution: LeaderExecution = { ...head, business } as LeaderExecution): LeaderActivityPage {
  return { version: 1, cursor: 3, oldest: 1, truncated: false, has_more: false, queried_at: '',
    executions: [execution], events: [
      { sequence: 1, execution: ref, kind: 'tool_started', key: 'tool', time: '', text: 'PRIVATE_PATH C:\\secret' },
      { sequence: 2, execution: ref, kind: 'message', key: 'message', time: '', text: 'PRIVATE_MODEL_TEXT',
        priority: 'status' } as LeaderActivityEvent & { priority: string },
      { sequence: 3, execution: ref, kind: 'result_received', key: 'result', time: '', text: 'PRIVATE_RESULT' },
    ] as LeaderActivityPage['events'],
  };
}

function connectedPanel(current = page()) {
  const client = new ApiClient('owner');
  let receive!: (value: LeaderActivityPage) => void;
  vi.spyOn(client, 'followLeader').mockImplementation(async (_after, _signal, fn) => { receive = fn; });
  const view = render(<LeaderActivityPanel client={client} snapshot={snapshot} />);
  act(() => receive(current));
  return { client, view, receive };
}

it('leads with verified business facts, exact current-object links and independent status; technical events stay collapsed and never expose raw text', () => {
  const { view } = connectedPanel();
  expect(screen.getByText(business.summary)).toBeTruthy();
  const facts = screen.getByRole('list', { name: '中心业务事实' });
  expect(within(facts).getByText('已登记任务')).toBeTruthy();
  expect(within(facts).getByText('3')).toBeTruthy(); // Count is not inferred from two displayed references.
  expect(within(facts).getByRole('link', { name: /真实录入需求/ }).getAttribute('href')).toBe('#requirements?id=req_1');
  expect(within(facts).getByRole('link', { name: /已登记的任务标题/ }).getAttribute('href')).toBe('#tasks?id=task_1');
  expect(within(facts).getByRole('link', { name: /决策/ }).getAttribute('href')).toBe('#blocks?id=decision%3Adecision_1');
  expect(within(facts).getByText(/missing_task/).tagName).not.toBe('A');
  expect(screen.getByText('收到执行结果，等待中心核对')).toBeTruthy();
  const technical = view.container.querySelector('details.leader-technical-activity') as HTMLDetailsElement;
  expect(technical.open).toBe(false);
  fireEvent.click(within(technical).getByText('技术活动（2 条）'));
  expect(technical.open).toBe(true);
  expect(within(technical).getByText('工具步骤已开始')).toBeTruthy();
  expect(view.container.textContent).not.toMatch(/PRIVATE_/);
  expect(screen.getByText('尚无停止确认')).toBeTruthy();
});

it('makes no business completion claim for a legacy or diagnostic-only execution', () => {
  const { view } = connectedPanel(page(head));
  expect(screen.getByText('Leader 正在处理；中心尚无已核实业务产出。')).toBeTruthy();
  expect(screen.queryByRole('list', { name: '中心业务事实' })).toBeNull();
  expect(view.container.textContent).not.toMatch(/PRIVATE_/);
  expect(screen.queryByText(/已登记任务/)).toBeNull();
});

it('keeps historical selection independent of later active heads and never displays later business facts as historical', async () => {
  const { client, view, receive } = connectedPanel();
  const historical = { ...head, ref: { ...ref, id: 'old-run', generation: 1 }, state: 'history_only',
    business: { summary: '历史业务状态不可核实', facts: [{ kind: 'tasks', label: '不应显示的后续任务数', count: 99 }] } } as LeaderExecution;
  vi.spyOn(client, 'read').mockResolvedValue({ ...page(historical), events: [], executions: [historical] });
  act(() => receive({ ...page(), executions: [page().executions![0], historical] }));
  fireEvent.change(screen.getByLabelText('查看记录'), { target: { value: historical.ref.id } });
  await waitFor(() => expect(client.read).toHaveBeenCalledWith('/leader/activity?kind=planning&id=old-run&limit=100', expect.anything()));
  expect(screen.queryByText('不应显示的后续任务数')).toBeNull();
  act(() => receive({ ...page(), cursor: 4 }));
  expect(screen.getByLabelText('查看记录')).toHaveProperty('value', historical.ref.id);
  expect(screen.getByText('历史业务状态不可核实')).toBeTruthy();
  expect(screen.queryByText(business.summary)).toBeNull();
  expect(view.container.textContent).not.toMatch(/PRIVATE_/);
});
