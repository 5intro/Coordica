import { fireEvent, render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { Candidate, Snapshot } from '../api.generated';
import { centerSnapshot } from '../test/connectionInfo';
import { localRun, localTask, nodeSnapshot } from '../test/nodeSnapshot';
import { emptyGoal } from './Planning';
import { Overview } from './Overview';

const candidate: Candidate = { baseline_version: 1, baseline_digest: 'fixture', id: 'candidate-fixed', version: 2, task_id: localTask.id, source_run_id: localRun.id, authorization_version: 1, policy_version: 1, base: 'B', head: 'H', main: 'M', commit: 'fixed-C', state: 'reviewing', detail: '', protected: false, approved_commit: '', checks: [], created_at: '' };
const show = (snapshot: Snapshot = centerSnapshot) => {
  const navigate = vi.fn();
  render(<Overview snapshot={snapshot} navigate={navigate} />);
  return navigate;
};

describe('Overview factual work lists', () => {
  it('shows project, saved goal, pause state and integrated progress with a requirement entry', () => {
    const navigate = show({ ...centerSnapshot, project: { ...centerSnapshot.project!, paused: true }, planning_document: { ...emptyGoal, objective: '交付真实工作列表' }, tasks: [{ ...localTask, state: 'integrated' }, { ...localTask, id: 'queued', state: 'ready' }] });
    expect(screen.getByRole('heading', { level: 1, name: '协作项目' })).toBeTruthy();
    expect(screen.getByText('交付真实工作列表')).toBeTruthy();
    expect(screen.getByText('已暂停')).toBeTruthy();
    expect(screen.getByText('1/2 已完成')).toBeTruthy();
    fireEvent.click(screen.getByRole('link', { name: '提交需求' }));
    expect(navigate).toHaveBeenCalledWith('requirements', undefined);
    expect(screen.queryByRole('region', { name: '人工待办' })).toBeNull();
  });

  it('keeps the complete goal available through a labelled disclosure', () => {
    const objective = '完整目标：' + '保留可展开的需求上下文。'.repeat(30);
    show({ ...centerSnapshot, planning_document: { ...emptyGoal, objective } });
    const toggle = screen.getByRole('button', { name: '展开目标' });
    const target = document.getElementById(toggle.getAttribute('aria-controls')!);
    expect(target?.textContent).toBe(objective);
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    fireEvent.click(toggle);
    expect(screen.getByRole('button', { name: '收起目标' }).getAttribute('aria-expanded')).toBe('true');
    expect(target?.textContent).toBe(objective);
    fireEvent.click(toggle);
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
  });

  it('collapses human work for ordinary holds and running work; shows actionable drafts and lost runs', () => {
    const view = render(<Overview snapshot={{ ...centerSnapshot, tasks: [{ ...localTask, hold_reason: '等待依赖' }], runs: [localRun] }} navigate={vi.fn()} />);
    expect(screen.queryByRole('region', { name: '人工待办' })).toBeNull();
    const navigate = vi.fn();
    view.rerender(<Overview snapshot={{ ...centerSnapshot, tasks: [{ ...localTask, state: 'draft' }], runs: [{ ...localRun, state: 'lost' }] }} navigate={navigate} />);
    const todos = within(screen.getByRole('region', { name: '人工待办' }));
    expect(todos.getAllByRole('button')).toHaveLength(1);
    const runLink = todos.getByRole('link', { name: /未确认静止/ });
    expect(runLink.getAttribute('href')).toBe(`#runs?id=${localRun.id}`);
    fireEvent.click(runLink, { ctrlKey: true });
    expect(navigate).not.toHaveBeenCalled();
    fireEvent.click(runLink);
    expect(navigate).toHaveBeenCalledWith('runs', localRun.id);
    expect(screen.queryByRole('dialog')).toBeNull();
    fireEvent.click(todos.getByRole('button', { name: /待批准/ }));
    expect(screen.getByRole('dialog', { name: localTask.title })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '打开任务页面 →' }));
    expect(navigate).toHaveBeenCalledWith('tasks', localTask.id);
    view.rerender(<Overview snapshot={{ ...centerSnapshot, runs: [{ ...localRun, state: 'lost', quiescent: true }] }} navigate={navigate} />);
    expect(screen.queryByRole('region', { name: '人工待办' })).toBeNull();
  });

  it('places a stop without a receipt above drafts and keeps overflow reachable', () => {
    const drafts = Array.from({ length: 5 }, (_, i) => ({ ...localTask, id: `draft-${i}`, title: `草稿 ${i}`, state: 'draft' }));
    const stopping = { ...localRun, id: 'run:stopping', state: 'cancel_requested', quiescent: false };
    const navigate = show({ ...centerSnapshot, tasks: drafts, runs: [stopping] });
    const attention = within(screen.getByRole('region', { name: '人工待办' }));
    expect(attention.getAllByRole('listitem')).toHaveLength(4);
    const first = within(attention.getAllByRole('listitem')[0]).getByRole('link', { name: /停止未确认/ });
    expect(first.getAttribute('href')).toBe('#runs?id=run%3Astopping');
    fireEvent.click(first);
    expect(navigate).toHaveBeenCalledWith('runs', stopping.id);
    fireEvent.click(attention.getByRole('button', { name: '查看全部' }));
    const all = within(screen.getByRole('dialog', { name: '需要你处理' }));
    fireEvent.click(all.getByRole('button', { name: /草稿 4/ }));
    expect(navigate).toHaveBeenCalledWith('tasks', 'draft-4');
  });

  it('deduplicates open decisions and removes resolved decisions from human work', () => {
    const decision = { id: 'decision-budget', version: 1, source_kind: 'task', source_id: localTask.id, source_version: 1, document_version: 1, authorization_version: 1, kind: 'budget_exhausted', evidence: '累计预算已用尽', actions: ['edit_budget'], status: 'pending', resolution: '' };
    const snapshot: Snapshot = { ...centerSnapshot, tasks: [{ ...localTask, hold_reason: '累计预算已用尽' }], decisions: [decision], blocks: [{ kind: 'task', object_id: localTask.id, reason: '累计预算已用尽', actions: ['edit_budget'] }] };
    const navigate = vi.fn();
    const view = render(<Overview snapshot={snapshot} navigate={navigate} />);
    const todos = within(screen.getByRole('region', { name: '人工待办' }));
    expect(todos.getAllByRole('button')).toHaveLength(1);
    fireEvent.click(todos.getByRole('button'));
    expect(navigate).toHaveBeenCalledWith('blocks', decision.id);
    expect(within(screen.getByRole('region', { name: '阻断池' })).getByLabelText('阻断池活动总数').textContent).toBe('1');
    view.rerender(<Overview snapshot={{ ...snapshot, decisions: [{ ...decision, status: 'resolved' }] }} navigate={navigate} />);
    expect(screen.queryByRole('region', { name: '人工待办' })).toBeNull();
  });

  it('uses four real pools with activity counts, scrollable pools and source navigation', () => {
    const requirements = Array.from({ length: 7 }, (_, index) => ({ id: `req-${index}`, version: 1, title: `需求 ${index}`, body: '原文', created_at: '' }));
    const tasks = Array.from({ length: 7 }, (_, index) => ({ ...localTask, id: `task-${index}`, title: `工作 ${index}`, requirement_ids: [`req-${index}`], state: index === 6 ? 'integrated' : 'ready', hold_reason: index === 0 ? 'budget' : '' }));
    const navigate = show({ ...centerSnapshot, requirements, tasks, candidates: [{ ...candidate, task_id: 'task-1' }, { ...candidate, id: 'history', state: 'landed' }] });
    for (const name of ['需求池', '任务池']) {
      const pool = within(screen.getByRole('region', { name }));
      expect(pool.getByLabelText(`${name}活动总数`).textContent).toBe('6');
      expect(pool.getAllByRole('button')).toHaveLength(6);
      expect(pool.getByRole('link', { name })).toBeTruthy();
    }
    const reviews = within(screen.getByRole('region', { name: '审查池' }));
    expect(reviews.getByLabelText('审查池活动总数').textContent).toBe('1');
    expect(reviews.getByText(/固定版本 fixed-C/)).toBeTruthy();
    fireEvent.click(reviews.getByRole('button'));
    expect(screen.getByRole('dialog', { name: '工作 1' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '打开审查页面 →' }));
    expect(navigate).toHaveBeenCalledWith('candidates', candidate.id);
    const blocks = within(screen.getByRole('region', { name: '阻断池' }));
    expect(blocks.getByText('预算限制')).toBeTruthy();
    expect(blocks.getByLabelText('阻断池活动总数').textContent).toBe('1');
    fireEvent.click(blocks.getByRole('button'));
    expect(screen.getByRole('dialog', { name: '工作 0' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '打开任务页面 →' }));
    expect(navigate).toHaveBeenCalledWith('tasks', 'task-0');
    fireEvent.click(within(screen.getByRole('region', { name: '需求池' })).getByRole('link', { name: '需求池' }));
    expect(navigate).toHaveBeenCalledWith('requirements', undefined);
  });

  it('separates a first unclaimed task from its delivered candidate on the task card', () => {
    const first = { ...localTask, state: 'ready', generation: 0, approved_version: 1, current_run_id: '', current_candidate_id: '', hold_reason: '' };
    const delivered = { ...first, state: 'awaiting_integration', generation: 1, current_candidate_id: candidate.id };
    const rows = (task: typeof first, candidates: Candidate[] = []) =>
      <Overview snapshot={{ ...centerSnapshot, tasks: [task], candidates, runs: [] }} navigate={vi.fn()} />;
    const view = render(rows(first));
    const pool = within(screen.getByRole('region', { name: '任务池' }));
    expect(pool.getByText('已批准，尚未领取')).toBeTruthy();
    const pinned = { ...first, tool: 'codex', codex_pilot_node_id: nodeSnapshot.node.id };
    view.rerender(<Overview snapshot={{ ...centerSnapshot, nodes: [nodeSnapshot.node], tasks: [pinned], runs: [] }} navigate={vi.fn()} />);
    expect(pool.getByText(`等待指定节点 ${nodeSnapshot.node.name} 领取`)).toBeTruthy();

    view.rerender(rows(delivered, [{ ...candidate, state: 'accepted', commit: '' }]));
    expect(pool.getByText('等待构建候选')).toBeTruthy();
    view.rerender(rows(delivered, [{ ...candidate, commit: '' }]));
    expect(pool.getByText('当前候选的固定版本待核对')).toBeTruthy();
    const past = { candidate: 'superseded', verdict: 'approve', findings: [], summary: '', run_id: 'previous-review' };
    view.rerender(rows(delivered, [{ ...candidate, review: past }]));
    expect(pool.getByText('候选已提交，待独立评审结论')).toBeTruthy();
    view.rerender(rows(delivered, [{ ...candidate, review: { ...past, candidate: candidate.commit } }]));
    expect(pool.getByText('当前候选 · 评审通过')).toBeTruthy();
    view.rerender(rows(delivered, [{ ...candidate, task_id: 'another-task' }, { ...candidate, id: 'old-candidate' }]));
    expect(pool.getByText('当前候选详情待核对')).toBeTruthy();
    view.rerender(rows({ ...delivered, hold_reason: 'human_decision' }, [candidate]));
    expect(pool.getByText(/阻断原因/)).toBeTruthy();
    expect(pool.queryByText('候选已提交，待独立评审结论')).toBeNull();
  });

  it('keeps the original requirement source separate from the designated executor in the preview', () => {
    const source = { ...nodeSnapshot.node, id: 'submitter', name: '提单演示机' };
    const executor = { ...nodeSnapshot.node, id: 'executor', name: '指定执行机', last_seen: '2020-01-01T00:00:00Z' };
    const requirement = { id: 'req', version: 1, title: '原始需求', body: '使用原提单内容', source_node_id: source.id, created_at: '' };
    const task = { ...localTask, state: 'ready', tool: 'codex', codex_pilot_node_id: executor.id, generation: 0,
      current_run_id: '', requirement_ids: [requirement.id] };
    const snapshot = { ...centerSnapshot, nodes: [source, executor], requirements: [requirement], tasks: [task] };
    const navigate = vi.fn();
    const view = render(<Overview snapshot={snapshot} navigate={navigate}/>);
    const requirementPool = within(screen.getByRole('region', { name: '需求池' }));
    fireEvent.click(requirementPool.getByRole('button', { name: /原始需求/ }));
    const origin = within(screen.getByRole('dialog', { name: requirement.title }));
    expect(origin.getByText(requirement.body)).toBeTruthy();
    expect(origin.getByText(source.name)).toBeTruthy();
    expect(origin.queryByText(executor.name)).toBeNull();
    fireEvent.click(origin.getByRole('tab', { name: '关联 1' }));
    fireEvent.click(origin.getByRole('button', { name: new RegExp(task.title) }));
    const panel = within(screen.getByRole('dialog', { name: task.title }));
    expect(panel.getByText('提交需求的节点').nextElementSibling?.textContent).toBe(source.name);
    expect(panel.getByText('指定执行节点').nextElementSibling?.textContent).toBe(executor.name);
    expect(panel.getByText('尚未领取')).toBeTruthy();
    expect(panel.queryByText(/在线/)).toBeNull();

    const renamed = { ...executor, name: '同一执行机改名' };
    view.rerender(<Overview snapshot={{ ...snapshot, nodes: [source, renamed] }} navigate={navigate} snapshotStale />);
    expect(panel.queryByText(executor.name)).toBeNull();
    expect(panel.getByText('指定执行节点').nextElementSibling?.textContent).toBe(renamed.name);
    expect(panel.getByText('中心状态未刷新，领取状态待核对')).toBeTruthy();
    expect(panel.queryByText('尚未领取')).toBeNull();
    view.rerender(<Overview snapshot={{ ...snapshot, nodes: [source] }} navigate={navigate} />);
    expect(panel.getByText('指定执行节点').nextElementSibling?.textContent).toBe('节点名称暂缺（executor）');
    expect(panel.getByText('提交需求的节点').nextElementSibling?.textContent).toBe(source.name);
    expect(navigate).not.toHaveBeenCalled();
  });

  it('reports a normal claim without pinning it and leaves mismatched or unavailable claim evidence unknown', () => {
    const runner = { ...nodeSnapshot.node, name: '普通领取主机' };
    const task = { ...localTask, tool: 'codex' };
    const run = { ...localRun, tool: task.tool };
    const snapshot = { ...centerSnapshot, nodes: [runner], tasks: [task], runs: [run] };
    const props = { navigate: vi.fn() };
    const view = render(<Overview snapshot={snapshot} {...props}/>);
    fireEvent.click(within(screen.getByRole('region', { name: '任务池' })).getByRole('button', { name: new RegExp(task.title) }));
    const panel = within(screen.getByRole('dialog', { name: task.title }));
    expect(panel.getByText('指定执行节点').nextElementSibling?.textContent).toBe('未指定');
    expect(panel.getByText(`已领取 · ${runner.name}`)).toBeTruthy();
    expect(panel.queryByText('尚未领取')).toBeNull();

    for (const evidence of [null, [{ ...run, task_id: 'other' }], [{ ...run, id: 'old-run' }],
      [{ ...run, generation: 0 }], [{ ...run, authorization_version: 2 }], [{ ...run, kind: 'review' }]]) {
      view.rerender(<Overview snapshot={{ ...snapshot, runs: evidence }} {...props}/>);
      expect(panel.getByText('领取状态待核对')).toBeTruthy();
      expect(panel.queryByText(/已领取|尚未领取/)).toBeNull();
    }
    const designated = { ...task, codex_pilot_node_id: 'different-node' };
    view.rerender(<Overview snapshot={{ ...snapshot, tasks: [designated] }} {...props}/>);
    expect(panel.getByText('领取状态待核对')).toBeTruthy();
    expect(panel.getByText('指定执行节点').nextElementSibling?.textContent).toBe('节点名称暂缺（different-node）');
    expect(panel.queryByText(runner.name)).toBeNull();
    const waiting = { ...task, state: 'ready', generation: 0, current_run_id: '' };
    view.rerender(<Overview snapshot={{ ...snapshot, tasks: [waiting] }} {...props}/>);
    expect(panel.getByText('领取状态待核对')).toBeTruthy();
    expect(panel.queryByText('尚未领取')).toBeNull();
    view.rerender(<Overview snapshot={{ ...snapshot, tasks: [waiting], runs: [] }} {...props}/>);
    expect(panel.getByText('尚未领取')).toBeTruthy();
  });

  it('distinguishes prechecks from Agent review and only requests protected approval when ready', () => {
    const snapshot: Snapshot = { ...centerSnapshot, tasks: [{ ...localTask, state: 'awaiting_integration', current_candidate_id: candidate.id }], candidates: [{ ...candidate, protected: true, state: 'prechecking' }] };
    const view = render(<Overview snapshot={snapshot} navigate={vi.fn()} />);
    expect(within(screen.getByRole('region', { name: '审查池' })).queryByRole('button')).toBeNull();
    expect(within(screen.getByRole('region', { name: '审查池' })).getByLabelText('审查池活动总数').textContent).toBe('0');
    expect(screen.queryByRole('region', { name: '人工待办' })).toBeNull();
    view.rerender(<Overview snapshot={{ ...snapshot, candidates: [{ ...snapshot.candidates![0], state: 'reviewing' }] }} navigate={vi.fn()} />);
    expect(screen.getByText('待审 / 审中')).toBeTruthy();
    expect(screen.queryByRole('region', { name: '人工待办' })).toBeNull();
    view.rerender(<Overview snapshot={{ ...snapshot, candidates: [{ ...snapshot.candidates![0], state: 'ready_to_land' }] }} navigate={vi.fn()} />);
    expect(within(screen.getByRole('region', { name: '人工待办' })).getByText('受保护变化等待固定 C 批准')).toBeTruthy();
    view.rerender(<Overview snapshot={{ ...snapshot, candidates: [{ ...snapshot.candidates![0], state: 'ready_to_land', approved_commit: candidate.commit }] }} navigate={vi.fn()} />);
    expect(screen.queryByRole('region', { name: '人工待办' })).toBeNull();
  });

  it('expands the selected host in place and opens the exact run even after the hosts reorder', () => {
    const navigate = vi.fn();
    const nodes = [nodeSnapshot.node, { ...nodeSnapshot.node, id: 'mac', name: 'Mac' }];
    const runs = nodes.flatMap((node) => [1, 2, 3].map((n) => ({ ...localRun, id: node.id + ':run/' + n, node_id: node.id })));
    const snapshot = { ...centerSnapshot, nodes, tasks: [localTask], runs };
    const view = render(<Overview snapshot={snapshot} navigate={navigate} />);
    const disclosure = (name: string) => within(screen.getByRole('region', { name })).getByText('查看其余 1 项活动').closest('details')!;
    const mac = disclosure('Mac');
    expect(mac.open).toBe(false);
    fireEvent.click(mac.querySelector('summary')!);
    view.rerender(<Overview snapshot={{ ...snapshot, nodes: [...nodes].reverse() }} navigate={navigate} />);
    expect(disclosure('Mac').open).toBe(true);
    expect(disclosure(nodes[0].name).open).toBe(false);
    fireEvent.click(within(mac).getByRole('button', { name: /已领取 · 执行待核对/ }));
    expect(navigate).not.toHaveBeenCalled();
    const dialog = within(screen.getByRole('dialog'));
    expect(dialog.getByText('已领取 · 执行待核对')).toBeTruthy();
    fireEvent.click(dialog.getByRole('tab', { name: /关联/ }));
    expect(dialog.getAllByRole('button', { name: /已领取 · 执行待核对/ })).toHaveLength(3);
    fireEvent.click(dialog.getByRole('button', { name: '打开运行页面 →' }));
    expect(navigate).toHaveBeenCalledWith('runs', 'mac:run/3');
  });

  it('groups actual instances by host, keeps unknown and lost hosts and never instantiates capabilities', () => {
    const navigate = show({ ...centerSnapshot, tasks: [localTask], nodes: [nodeSnapshot.node, { ...nodeSnapshot.node, id: 'idle', name: '空闲主机', revoked: true }], runs: [localRun, { ...localRun, id: 'review-run', kind: 'review' }, { ...localRun, id: 'lost-run', node_id: 'unknown-host', state: 'lost' }, { ...localRun, id: 'finished', state: 'succeeded' }] });
    const hosts = within(screen.getByRole('complementary', { name: '主机运行动态' }));
    const active = within(hosts.getByRole('region', { name: nodeSnapshot.node.name }));
    expect(active.getAllByRole('button')).toHaveLength(2);
    expect(active.getAllByText('已领取 · 执行待核对')).toHaveLength(2);
    expect(active.queryByText(/正在执行/)).toBeNull();
    expect(active.getByRole('button', { name: /dsh.*独立审查.*12 秒/ })).toBeTruthy();
    fireEvent.click(active.getByRole('button', { name: /独立审查/ }));
    expect(screen.getByRole('dialog', { name: localTask.title })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '打开运行页面 →' }));
    expect(navigate).toHaveBeenCalledWith('runs', 'review-run');
    expect(hosts.queryByRole('region', { name: '空闲主机' })).toBeNull();
    const unknown = within(hosts.getByRole('region', { name: '主机未命名' }));
    expect(unknown.getByText('失联 · 未确认静止')).toBeTruthy();
    expect(hosts.queryByText(/实例 finished/)).toBeNull();
  });

  it('counts only registered nodes and preserves exact outstanding evidence through a stale snapshot', () => {
    const nodes = [{ ...nodeSnapshot.node, name: 'Win' }, { ...nodeSnapshot.node, name: 'Mac', id: 'mac' }];
    const stopping = { ...localRun, id: 'missing:stop', node_id: 'missing', state: 'cancel_requested', quiescent: false };
    const center = { ...localRun, id: 'center-test', node_id: 'center', kind: 'verification', tool: 'program' };
    const drafts = Array.from({ length: 4 }, (_, i) => ({ ...localTask, id: `draft-${i}`, state: 'draft' }));
    const snapshot = { ...centerSnapshot, nodes, runs: [localRun, stopping, center], tasks: [localTask, ...drafts] };
    const navigate = vi.fn();
    const view = render(<Overview snapshot={snapshot} navigate={navigate} />);
    const hosts = within(screen.getByRole('complementary', { name: '主机运行动态' }));
    expect(hosts.getByText('已登记 2 台')).toBeTruthy();
    expect(within(hosts.getByRole('region', { name: '中心程序执行' })).getByText('中心运行中')).toBeTruthy();
    expect(hosts.queryByText(/4 台主机|空闲|可执行/)).toBeNull();
    expect(hosts.getAllByRole('region').map((node) => node.getAttribute('aria-label')))
      .toEqual(['Win', '主机未命名', '中心程序执行', 'Mac']);
    const stopLink = () => screen.getByRole('link', { name: /停止未确认/ });
    view.rerender(<Overview snapshot={snapshot} snapshotStale navigate={navigate} />);
    expect(screen.getByText('上次快照 · 状态待核对')).toBeTruthy();
    expect(hosts.queryByText(/无活动运行记录|正在执行|已领取/)).toBeNull();
    expect(stopLink().getAttribute('href')).toBe('#runs?id=missing%3Astop');
    fireEvent.click(screen.getByRole('button', { name: '查看全部' }));
    expect(screen.getByRole('dialog', { name: '上次待办' })).toBeTruthy();
    fireEvent.keyDown(document, { key: 'Escape' });
    view.rerender(<Overview snapshot={snapshot} navigate={navigate} />);
    expect(screen.queryByText('上次快照 · 状态待核对')).toBeNull();
    fireEvent.click(stopLink());
    expect(navigate).toHaveBeenCalledWith('runs', stopping.id);
  });

  it('uses the current requirement revision and keeps an active fourth node visible', () => {
    const nodes = Array.from({ length: 4 }, (_, i) => ({ ...nodeSnapshot.node, id: `node-${i}`, name: `主机 ${i}` }));
    const oldRequirement = { id: 'revised', version: 2, content_revision: 2, title: '已修订需求', body: 'v2', created_at: '' };
    const draftRequirement = { ...oldRequirement, id: 'with-draft', title: '本版有草稿的需求' };
    const old = { ...localTask, id: 'old', state: 'integrated', requirement_ids: ['revised'], requirement_revisions: { revised: 1 } };
    const draft = { ...localTask, id: 'draft', state: 'draft', requirement_ids: ['with-draft'], requirement_revisions: { 'with-draft': 2 } };
    const run = { ...localRun, node_id: nodes[3].id, state: 'running', quiescent: false, progress: {
      state: 'activity_observed', checked_at: '2026-12-09T02:00:00Z',
      observation: { sequence: 1, messages: 1, tool_started: 0, tool_completed: 0, plans: 0 },
    } };
    const snapshot = { ...centerSnapshot, nodes, requirements: [oldRequirement, draftRequirement], tasks: [old, draft, localTask], runs: [run] };
    const view = render(<Overview snapshot={snapshot} navigate={vi.fn()} />);
    const reqs = within(screen.getByRole('region', { name: '需求池' }));
    expect(reqs.getByRole('button', { name: /已修订需求.*本版待规划/ })).toBeTruthy();
    expect(reqs.getByRole('button', { name: /本版有草稿的需求.*本版待批准/ })).toBeTruthy();
    const hosts = within(screen.getByRole('complementary', { name: '主机运行动态' }));
    expect(within(hosts.getByRole('region', { name: nodes[3].name })).getByText('正在执行 · 已上报活动')).toBeTruthy();
    view.rerender(<Overview snapshot={snapshot} snapshotStale navigate={vi.fn()} />);
    expect(within(hosts.getByRole('region', { name: nodes[3].name })).getByText('运行状态待核对')).toBeTruthy();
  });

  it('shows truthful empty pools, idle hosts and unknown goals', () => {
    show({ ...centerSnapshot, nodes: [nodeSnapshot.node] });
    for (const text of ['暂无活动需求', '暂无活动任务', '暂无活动候选', '暂无阻断', '尚未记录目标', '无活动运行记录']) expect(screen.getByText(text)).toBeTruthy();
    expect(screen.queryByRole('region', { name: '人工待办' })).toBeNull();
  });

  it('shows no-host and no-project states without fabricating work', () => {
    const view = render(<Overview snapshot={centerSnapshot} navigate={vi.fn()} />);
    expect(screen.getByText('尚无主机或运行记录')).toBeTruthy();
    expect(screen.getByRole('link', { name: /接入 Runner/ }).getAttribute('href')).toBe('#connection');
    view.rerender(<Overview snapshot={centerSnapshot} snapshotStale navigate={vi.fn()} />);
    expect(screen.queryByRole('link', { name: /接入 Runner/ })).toBeNull();
    expect(screen.queryByText('暂无阻断')).toBeNull();
    view.rerender(<Overview snapshot={{ ...centerSnapshot, project: null }} navigate={vi.fn()} />);
    expect(screen.getByRole('heading', { name: '尚无项目' })).toBeTruthy();
  });
});


it('shows the current lifecycle or work-share developer in task preview and never claims a different node took directed work',()=>{
  const intended={...nodeSnapshot.node,id:'intended',name:'同名主机'};
  const other={...nodeSnapshot.node,id:'other',name:'同名主机'};
  const task={...localTask,tool:'dsh',development_node_id:intended.id,assigned_node_id:other.id};
  const snapshot={...centerSnapshot,nodes:[intended,other],tasks:[task],runs:[{...localRun,node_id:other.id}]};
  const props={navigate:vi.fn()};
  const view=render(<Overview snapshot={snapshot} {...props}/>);
  fireEvent.click(within(screen.getByRole('region',{name:'任务池'})).getByRole('button',{name:new RegExp(task.title)}));
  const panel=within(screen.getByRole('dialog',{name:task.title}));
  expect(panel.getByText('指定执行节点').nextElementSibling?.textContent).toBe('同名主机（intended）');
  expect(panel.getByText('领取状态待核对')).toBeTruthy();
  view.rerender(<Overview snapshot={{...snapshot,runs:[{...localRun,node_id:intended.id}]}} {...props}/>);
  expect(panel.getByText('已领取 · 同名主机（intended）')).toBeTruthy();
  const shared={...task,development_node_id:undefined,assigned_node_id:other.id};
  view.rerender(<Overview snapshot={{...snapshot,tasks:[shared]}} {...props}/>);
  expect(panel.getByText('指定执行节点').nextElementSibling?.textContent).toBe('同名主机（other）');
  expect(panel.getByText('已领取 · 同名主机（other）')).toBeTruthy();
});
