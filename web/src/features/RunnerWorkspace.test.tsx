import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest';
import { LocalClient } from '../api/localClient';
import { nodeSnapshot, localRun } from '../test/nodeSnapshot';
import { RunnerWorkspace } from './RunnerWorkspace';

beforeEach(() => { window.history.replaceState(null, '', '/'); vi.spyOn(window,'scrollTo').mockImplementation(() => {}); });
afterEach(() => vi.unstubAllGlobals());

const progress = {
  checked_at: localRun.started_at, state: 'activity_observed',
  observation: { sequence: 1, tool_started: 1, tool_completed: 0, messages: 0, plans: 0 },
};
const dock = () => within(screen.getByRole('navigation', { name: '本机工作台页面' }));
const openPage = (name: string) => fireEvent.click(dock().getByRole('button', { name }));

describe('local Runner workbench', () => {
  it('keeps the Windows diagnostic entry visible when explicit capability access is denied', async () => {
    const client = new LocalClient();
    vi.spyOn(client, 'snapshot').mockResolvedValue({ ...nodeSnapshot, workspace_access: { role:'node', project_id:'project_fixture', node_id:nodeSnapshot.node.id, capabilities:['read_own_runs','read_assigned_tasks'] } });
    render(<RunnerWorkspace client={client}/>);
    await screen.findByRole('navigation', { name:'本机工作台页面' });
    openPage('Agent 管理');
    expect(screen.getByRole('heading',{name:'正式 Codex 执行诊断'})).toBeTruthy();
    expect(screen.getByText(/Owner 未授权读取本机能力，正式诊断不可读取或启动/)).toBeTruthy();
    expect(screen.queryByRole('button',{name:'运行正式诊断'})).toBeNull();
  });

  it('offers center navigation only for a safe same-machine link and does not fetch owner state', async () => {
    const client = new LocalClient();
    vi.spyOn(client, 'snapshot').mockResolvedValue(nodeSnapshot);
    const rendered = render(<RunnerWorkspace client={client} centerConsoleURL="http://127.0.0.1:8080" />);
    await screen.findByText('规范化问候姓名');
    fireEvent.click(screen.getByText('同机中心 · 需 owner 登录'));
    expect(screen.getByRole('link', { name: '中心任务池 ↗' }).getAttribute('href')).toBe('http://127.0.0.1:8080/#tasks');
    expect(screen.getByRole('link', { name: '中心需求池 ↗' }).getAttribute('href')).toBe('http://127.0.0.1:8080/#requirements');
    expect(screen.getByRole('link', { name: '中心配置与接入 ↗' }).getAttribute('href')).toBe('http://127.0.0.1:8080/#connection');
    expect(screen.getByRole('link', { name: '中心阻断管理 ↗' }).getAttribute('href')).toBe('http://127.0.0.1:8080/#blocks');
    expect(screen.getByRole('link', { name: '中心 Agents 管理 ↗' }).getAttribute('href')).toBe('http://127.0.0.1:8080/#agents');
    expect(screen.queryByLabelText('Owner token')).toBeNull();
    rendered.rerender(<RunnerWorkspace client={client} centerConsoleURL="https://evil.example" />);
    expect(screen.queryByRole('navigation', { name: '同机中心工作台' })).toBeNull();
    expect(screen.queryByRole('button', { name: '配对节点 ＋' })).toBeNull();
    expect(screen.queryByRole('button', { name: '撤销节点' })).toBeNull();
    rendered.rerender(<RunnerWorkspace client={client} />);
    expect(screen.queryByRole('link', { name: '中心任务池 ↗' })).toBeNull();
  });

  it('waits for the first node identity before offering local navigation', async () => {
    const client = new LocalClient();
    let ready!: (value: typeof nodeSnapshot) => void;
    vi.spyOn(client, 'snapshot').mockReturnValue(new Promise(resolve => { ready = resolve; }));
    render(<RunnerWorkspace client={client} />);
    expect(screen.queryByRole('navigation', { name: '本机工作台页面' })).toBeNull();
    ready(nodeSnapshot);
    await screen.findByRole('navigation', { name: '本机工作台页面' });
    openPage('向 Leader 提要求');
    expect(screen.getByLabelText('需求标题')).toBeTruthy();
  });

  it('keeps local navigation in the page and exposes execution IDs only in technical details', async () => {
    const client = new LocalClient();
    vi.spyOn(client, 'snapshot').mockResolvedValue(nodeSnapshot);
    const { container } = render(<RunnerWorkspace client={client} />);
    await screen.findByText('规范化问候姓名');
    expect(container.querySelector('.workspace-topbar .wordmark')).toBeTruthy();
    expect(container.querySelector('.glass-dock')).toBeTruthy();
    expect(dock().getAllByRole('button').map(button => button.getAttribute('aria-label')))
      .toEqual(['总览', '需求池', '任务池', '审查池', '阻断池', 'Agent 管理', '文档', '向 Leader 提要求', '测试中心', '设置']);
    expect(dock().getByRole('button', { name: '总览' }).getAttribute('aria-current')).toBe('page');
    expect(screen.getByText('已领取 · 执行待核对', { selector: '.status' })).toBeTruthy();
    expect(screen.queryByText(/正在执行|实现中/)).toBeNull();
    const technical = screen.getByText(localRun.id).closest('details')!;
    expect(technical.open).toBe(false);
    fireEvent.click(technical.querySelector('summary')!);
    expect(technical.open).toBe(true);
    fireEvent.click(screen.getByRole('button', { name: '向 Leader 提要求' }));
    expect(dock().getByRole('button', { name: '向 Leader 提要求' }).getAttribute('aria-current')).toBe('page');
    expect(screen.getByLabelText('需求标题')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /总览/ }));
    expect(screen.getByText('规范化问候姓名')).toBeTruthy();
  });

  it('shows actual local execution and keeps the last state visibly stale when disconnected', async () => {
    const client = new LocalClient();
    vi.spyOn(client, 'snapshot').mockResolvedValueOnce({ ...nodeSnapshot, runs: [{ ...localRun, progress }] }).mockRejectedValueOnce(new Error('中心离线'));
    render(<RunnerWorkspace client={client} />);
    await screen.findByText('规范化问候姓名');
    expect(screen.getByText('正在执行 · 已上报活动', { selector: '.status' })).toBeTruthy();
    expect(screen.getByText('已计入 12 秒')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '撤销节点' })).toBeNull();
    expect(screen.queryByRole('button', { name: '批准任务' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '刷新 ↻' }));
    await screen.findByRole('alert');
    expect(screen.getByRole('alert').textContent).toContain('上次成功取得的状态');
    expect(screen.getByText('规范化问候姓名')).toBeTruthy();
    expect(screen.queryByText(/正在执行|中心已连接/)).toBeNull();
    expect(screen.getByText('上次记录 · 状态待核对')).toBeTruthy();
    openPage('向 Leader 提要求');
    expect((screen.getByRole('button', { name: '提交到中心' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('attributes a completed Run to the Center and shows how to verify its local acknowledgement', async () => {
    const client = new LocalClient();
    vi.spyOn(client, 'snapshot').mockResolvedValue({ ...nodeSnapshot, runs: [{ ...localRun, state: 'succeeded', quiescent: true }] });
    render(<RunnerWorkspace client={client} />);
    await screen.findByRole('heading', { name: /中心记录的本机执行/ });
    expect(screen.getByText(/中心暂无进行中的执行记录/)).toBeTruthy();
    expect(screen.queryByText(/当前空闲/)).toBeNull();
    const identity = screen.getByText('规范化问候姓名').closest('details')!;
    expect(within(identity).getByText('执行完成')).toBeTruthy();
    expect(within(identity).getByText('已确认静止')).toBeTruthy();
    expect(within(identity).getByText(localRun.id)).toBeTruthy();
    const guide = screen.getByText('如何核对完成回执').closest('details')!;
    fireEvent.click(within(guide).getByText('如何核对完成回执'));
    expect(guide.open).toBe(true);
    expect(within(guide).getByText('handoff.pending')).toBeTruthy();
    expect(within(guide).getByText('handoff.acknowledged')).toBeTruthy();
  });

  it('does not label a lost unconfirmed process as actively developing', async () => {
    const client = new LocalClient();
    vi.spyOn(client, 'snapshot').mockResolvedValue({ ...nodeSnapshot, runs: [{ ...localRun, state: 'lost', finished_at: localRun.deadline }] });
    render(<RunnerWorkspace client={client} />);
    await screen.findByText('失联 · 未确认停止');
    expect(screen.queryByText('实现中')).toBeNull();
    expect(screen.getByText(/中心收尾记录/)).toBeTruthy();
    expect(screen.queryByText('已确认静止')).toBeNull();
  });

  it('collapses all tool diagnostics while keeping executions, pause and connection errors visible', async () => {
    const client = new LocalClient();
    const capabilities = Array.from({ length: 6 }, (_, index) => ({
      ...nodeSnapshot.node.capabilities![0], tool: `tool-${index}`, available: index < 2,
      version: `version-${index}`, protocol: `protocol-${index}`,
      structured: index % 2 === 0, cancel: index % 2 === 0, review: index % 2 === 0,
      read_only: index % 2 !== 0, resume: index % 2 !== 0,
      detail: `tool-${index}: version detected; protocol/capabilities declared; raw diagnostic`,
    }));
    vi.spyOn(client, 'snapshot').mockResolvedValueOnce({
      ...nodeSnapshot, project_paused: true, node: { ...nodeSnapshot.node, capabilities },
      runs: [localRun, { ...localRun, id: 'cancel-run', state: 'cancel_requested' },
        { ...localRun, id: 'lost-run', state: 'lost' },
        { ...localRun, id: 'failed-run', state: 'failed', quiescent: false }],
    }).mockRejectedValueOnce(new Error('中心离线'));
    const { container } = render(<RunnerWorkspace client={client} />);
    await screen.findByText('2 / 6 通过');
    // Model native details visibility: closed groups contribute only their summary text.
    const visibleText = () => {
      const copy = container.cloneNode(true) as HTMLElement;
      copy.querySelectorAll('details:not([open])').forEach((group) => {
        group.replaceChildren(group.querySelector('summary')!);
      });
      return copy.textContent!;
    };
    for (const capability of capabilities) {
      expect(visibleText()).not.toContain(capability.detail);
      expect(visibleText()).not.toContain(capability.version);
    }
    expect(container.querySelectorAll('.runner-execution')).toHaveLength(4);
    expect(visibleText()).toContain('规范化问候姓名');
    expect(visibleText()).toContain('未确认静止');
    expect(visibleText()).toContain('失联 · 未确认停止');
    expect(visibleText()).toContain('中心项目已暂停');
    expect(visibleText()).toContain('Coordica · 本机 Runner');
    fireEvent.click(screen.getByRole('button', { name: '刷新 ↻' }));
    await screen.findByRole('alert');
    expect(visibleText()).toContain('中心离线');
    expect(visibleText()).toContain('上次成功取得的状态');
    expect(container.querySelectorAll('.runner-execution')).toHaveLength(4);
    openPage('Agent 管理');
    const details = container.querySelector<HTMLElement>('.runner-tools')!;
    for (const summary of details.querySelectorAll('summary')) fireEvent.click(summary);
    for (const capability of capabilities) {
      expect(visibleText()).toContain(capability.detail);
      expect(visibleText()).toContain(capability.version);
      expect(visibleText()).toContain(`协议：${capability.protocol}`);
    }
    expect(within(details).getAllByText('探测可用')).toHaveLength(2);
    expect(within(details).getAllByText('探测不可用')).toHaveLength(4);
    expect(within(details).getAllByText('结构化输出：支持 · 取消：支持 · 独立评审：支持')).toHaveLength(3);
    expect(within(details).getAllByText('结构化输出：未声明 · 取消：未声明 · 独立评审：未声明')).toHaveLength(3);
    expect(within(details).getAllByText('只读：支持 · 恢复：支持')).toHaveLength(3);
    expect(within(details).getAllByText('只读：未声明 · 恢复：未声明')).toHaveLength(3);
  });

  it('keeps empty and unavailable capability reports truthful without empty version placeholders', async () => {
    const client = new LocalClient();
    vi.spyOn(client, 'snapshot').mockResolvedValueOnce({
      ...nodeSnapshot, node: { ...nodeSnapshot.node, capabilities: [] },
    }).mockResolvedValueOnce({
      ...nodeSnapshot, node: { ...nodeSnapshot.node, last_seen: new Date().toISOString(), capabilities: [{
        ...nodeSnapshot.node.capabilities![0], available: false, version: '', protocol: '',
        detail: 'probe failed: executable missing',
        ...{discovery_code: 'entry_not_found'},
      }] },
    });
    render(<RunnerWorkspace client={client} />);
    await screen.findByText('尚未报告 Agent 工具能力。');
    openPage('Agent 管理');
    const details = screen.getByText('尚未报告 Agent 工具能力。').closest('section')!;
    expect(within(details).getByText('尚未报告 Agent 工具能力。')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '刷新 ↻' }));
    await screen.findByText(/未找到 DSH CLI 入口/);
    expect(within(details).queryByText('probe failed: executable missing')).toBeNull();
    expect(within(details).getByText('探测不可用')).toBeTruthy();
    expect(within(details).queryByText('版本未知')).toBeNull();
    expect(within(details).queryByText(/协议未报告/)).toBeNull();
    openPage('总览');
    expect(screen.getByText('规范化问候姓名')).toBeTruthy();
  });

  it('keeps an unsent draft local to the node across Dock navigation without implicit requests', async () => {
    const client = new LocalClient();
    const read = vi.spyOn(client, 'snapshot').mockResolvedValue(nodeSnapshot);
    const send = vi.spyOn(client, 'submitRequirement');
    render(<RunnerWorkspace client={client} />);
    await screen.findByText('规范化问候姓名');
    fireEvent.click(screen.getByRole('button', { name: '新需求' }));
    fireEvent.change(screen.getByLabelText('原始需求与成功条件'), { target: { value: '本机草稿' } });
    openPage('Agent 管理');
    openPage('任务池'); fireEvent.click(screen.getByRole('button', { name: '执行记录' }));
    expect(screen.getByText(localRun.id)).toBeTruthy();
    openPage('向 Leader 提要求');
    expect(screen.getByDisplayValue('本机草稿')).toBeTruthy();
    expect(read).toHaveBeenCalledTimes(1);
    read.mockResolvedValue({ ...nodeSnapshot, node: { ...nodeSnapshot.node, name: '另一节点', id: 'another' }, tasks: [], runs: [] });
    fireEvent.click(screen.getByRole('button', { name: '刷新 ↻' }));
    await screen.findByRole('heading', { name: '另一节点' });
    openPage('向 Leader 提要求');
    expect(screen.queryByDisplayValue('本机草稿')).toBeNull();
    expect(send).not.toHaveBeenCalled();
  });

  it('keeps older unconfirmed work visible beside recent history and all Run IDs in the full view', async () => {
    const client = new LocalClient();
    const runs = [{ ...localRun, state: 'lost' }, { ...localRun, id: 'prior-failed', state: 'failed' }, ...Array.from({ length: 6 }, (_, index) => ({
      ...localRun, id: 'run-' + index, state: 'succeeded', quiescent: true,
    }))];
    vi.spyOn(client, 'snapshot').mockResolvedValue({ ...nodeSnapshot, runs });
    render(<RunnerWorkspace client={client} />);
    await screen.findByText('失联 · 未确认停止');
    expect(screen.getByText(localRun.id)).toBeTruthy();
    expect(screen.getByText('prior-failed')).toBeTruthy();
    expect(screen.getByText('2 项尚未确认静止')).toBeTruthy();
    expect(screen.getByText('run-5')).toBeTruthy();
    expect(screen.queryByText('run-0')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /全部记录/ }));
    for (const run of runs) expect(screen.getByText(run.id)).toBeTruthy();
  });

  it('preserves a failed requirement draft for retry and clears it only after a receipt', async () => {
    const client = new LocalClient();
    vi.spyOn(client, 'snapshot').mockResolvedValue(nodeSnapshot);
    const submit = vi.spyOn(client, 'submitRequirement').mockRejectedValueOnce(new Error('中心连接中断'))
      .mockResolvedValueOnce({ id: 'req_1', version: 1, title: '新增搜索', body: '按名称搜索', source_node_id: 'node_local', created_at: '2026-12-05T00:00:00Z' });
    render(<RunnerWorkspace client={client} />);
    await screen.findByText('规范化问候姓名');
    fireEvent.click(screen.getByRole('button', { name: /向 Leader 提要求/ }));
    const title = screen.getByLabelText('需求标题') as HTMLInputElement;
    const body = screen.getByLabelText('原始需求与成功条件') as HTMLTextAreaElement;
    fireEvent.change(title, { target: { value: '新增搜索' } });
    fireEvent.change(body, { target: { value: '按名称搜索' } });
    fireEvent.click(screen.getByRole('button', { name: '提交到中心' }));
    await screen.findByText('中心连接中断');
    expect(title.value).toBe('新增搜索');
    expect(body.value).toBe('按名称搜索');
    fireEvent.click(screen.getByRole('button', { name: '提交到中心' }));
    await waitFor(() => expect(title.value).toBe(''));
    expect(submit).toHaveBeenCalledTimes(2);
    expect(submit).toHaveBeenLastCalledWith({ title: '新增搜索', body: '按名称搜索' }, nodeSnapshot.node.id);
    expect(screen.getByRole('status').textContent).toContain('需求已提交到中心需求池');
    expect(within(screen.getByRole('region', { name: '本次提交回执' })).getByText('req_1')).toBeTruthy();
  });

  it('opens the latest node record from local activity and copies only its ID without a submit', async () => {
    const writeText = vi.fn().mockRejectedValueOnce(new Error('clipboard denied')).mockResolvedValueOnce(undefined);
    vi.stubGlobal('navigator', { clipboard: { writeText } });
    const client = new LocalClient();
    const submit = vi.spyOn(client, 'submitRequirement');
    const req = { id: 'req-latest', version: 1, title: '新需求', body: '仅在历史显示的正文',
      source_node_id: 'node_local', created_at: '2026-12-05T00:00:00Z' };
    vi.spyOn(client, 'snapshot').mockResolvedValueOnce({
      ...nodeSnapshot, requirements: [req, { ...req, id: 'req-old', created_at: '2026-12-04T00:00:00Z' }],
    }).mockRejectedValueOnce(new Error('中心离线'));
    render(<RunnerWorkspace client={client} />);
    const record = within(await screen.findByRole('region', { name: '最新本机提交记录' }));
    expect(record.getByText(req.id)).toBeTruthy();
    expect(record.queryByText(req.body)).toBeNull();
    const copy = record.getByRole('button', { name: '复制需求 ID' });
    fireEvent.click(copy);
    await record.findByRole('alert');
    expect(record.getByText(req.id)).toBeTruthy();
    fireEvent.click(copy);
    await record.findByText('需求 ID 已复制。');
    expect(writeText.mock.calls).toEqual([[req.id], [req.id]]);
    expect(submit).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: '刷新 ↻' }));
    await record.findByText('暂时无法读取最新本机提交记录。');
    expect(record.queryByRole('button', { name: '复制需求 ID' })).toBeNull();
  });

  it('keeps the exact POST receipt while history shows a later submission from the same node', async () => {
    const client = new LocalClient();
    const posted = { id: 'first', version: 1, title: '同题', body: '第一条', source_node_id: 'node_local', created_at: '2026-01-01T05:00:01Z' };
    const later = { ...posted, id: 'second', state: 'withdrawn', body: '第二条', created_at: '2026-01-01T05:00:01.5Z' };
    const read = vi.spyOn(client, 'snapshot').mockResolvedValue({ ...nodeSnapshot, requirements: [later] });
    const submit = vi.spyOn(client, 'submitRequirement').mockResolvedValue(posted);
    render(<RunnerWorkspace client={client} />);
    const latest = within(await screen.findByRole('region', { name: '最新本机提交记录' }));
    await latest.findByText(later.id);
    expect(latest.getByText('已撤回。')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /向 Leader 提要求/ }));
    fireEvent.change(screen.getByLabelText('需求标题'), { target: { value: posted.title } });
    fireEvent.change(screen.getByLabelText('原始需求与成功条件'), { target: { value: posted.body } });
    fireEvent.click(screen.getByRole('button', { name: '提交到中心' }));
    const receipt = within(await screen.findByRole('region', { name: '本次提交回执' }));
    expect(receipt.getByText(posted.id)).toBeTruthy();
    expect(receipt.queryByText(later.id)).toBeNull();
    expect(receipt.queryByText('已撤回。')).toBeNull();
    const unknown = '尚未核实中心对这条需求的最新处置。';
    expect(receipt.getByText(unknown)).toBeTruthy();
    const withdrawn = { ...nodeSnapshot, requirements: [later, { ...posted, state: 'withdrawn', version: 2 }] };
    const refresh = () => fireEvent.click(screen.getByRole('button', { name: '刷新 ↻' }));
    read.mockResolvedValue(withdrawn);
    refresh();
    await receipt.findByText('已撤回。');
    expect(screen.getByText('已撤回 · v2')).toBeTruthy();
    expect(receipt.getByText(posted.id)).toBeTruthy();
    read.mockRejectedValue(new Error('中心未连接'));
    refresh();
    await receipt.findByText('上次确认已撤回，当前无法刷新。');
    expect(screen.getByText('上次确认已撤回 · v2')).toBeTruthy();
    expect(receipt.getByText(posted.id)).toBeTruthy();
    expect(receipt.queryByText('已撤回。')).toBeNull();
    read.mockResolvedValue(withdrawn);
    refresh();
    await receipt.findByText('已撤回。');

    // A newer authoritative read omits the POST's ID. A later outage cannot revive its old disposition.
    read.mockResolvedValue({ ...nodeSnapshot, requirements: [later] });
    refresh();
    await receipt.findByText(unknown);
    read.mockRejectedValue(new Error('中心未连接'));
    refresh();
    await screen.findByText(/当前显示上次成功取得的状态/);
    expect(receipt.getByText(unknown)).toBeTruthy();
    expect(receipt.queryByText(/已撤回/)).toBeNull();
    expect(receipt.getByText(posted.id)).toBeTruthy();
    expect(submit).toHaveBeenCalledTimes(1);
  });

  it('copies a history card’s own ID beside a same-title POST receipt and after a failed refresh', async () => {
    const writeText = vi.fn().mockRejectedValueOnce(new Error('clipboard denied')).mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { clipboard: { writeText } });
    const client = new LocalClient();
    const first = { id: 'req-first', version: 1, title: '同名需求', body: '原需求正文', source_node_id: 'node_local',
      created_at: '2026-12-05T00:00:00Z' };
    const second = { ...first, id: 'req-second', body: '较新需求正文', created_at: '2026-12-05T00:01:00Z' };
    const state = { ...nodeSnapshot, requirements: [second, first] };
    const read = vi.spyOn(client, 'snapshot').mockResolvedValue(state);
    const submit = vi.spyOn(client, 'submitRequirement').mockResolvedValue(second);
    render(<RunnerWorkspace client={client} />);
    await screen.findByText(second.id);
    fireEvent.click(screen.getByRole('button', { name: '向 Leader 提要求' }));
    fireEvent.change(screen.getByLabelText('需求标题'), { target: { value: second.title } });
    fireEvent.change(screen.getByLabelText('原始需求与成功条件'), { target: { value: second.body } });
    fireEvent.click(screen.getByRole('button', { name: '提交到中心' }));
    const receipt = within(await screen.findByRole('region', { name: '本次提交回执' }));
    expect(receipt.getByText(second.id)).toBeTruthy();

    const oldCard = within(screen.getByText(first.body).closest('article')!);
    const newCard = within(screen.getByText(second.body).closest('article')!);
    const details = oldCard.getByText(first.id).closest('details')!;
    expect(details.open).toBe(false);
    fireEvent.click(oldCard.getByRole('button', { name: '复制需求 ID' }));
    await oldCard.findByRole('alert');
    expect(details.open).toBe(true);
    expect(newCard.queryByRole('alert')).toBeNull();
    expect(receipt.queryByRole('alert')).toBeNull();

    read.mockRejectedValue(new Error('中心离线'));
    fireEvent.click(screen.getByRole('button', { name: '刷新 ↻' }));
    await screen.findByText(/上次成功取得的状态/);
    fireEvent.click(oldCard.getByRole('button', { name: '复制需求 ID' }));
    await oldCard.findByText('需求 ID 已复制。');
    fireEvent.click(newCard.getByRole('button', { name: '复制需求 ID' }));
    await newCard.findByText('需求 ID 已复制。');
    expect(writeText.mock.calls).toEqual([[first.id], [first.id], [second.id]]);
    expect(receipt.getByText(second.id)).toBeTruthy();
    expect(submit).toHaveBeenCalledTimes(1);
  });

  it('keeps the draft and withholds a receipt that names another node', async () => {
    const client = new LocalClient();
    vi.spyOn(client, 'snapshot').mockResolvedValue(nodeSnapshot);
    vi.spyOn(client, 'submitRequirement').mockResolvedValue({
      id: 'req-other', version: 1, title: '其他节点的需求', body: '另一个节点的正文',
      source_node_id: 'node_other', created_at: '2026-12-05T00:00:00Z',
    });
    render(<RunnerWorkspace client={client} />);
    await screen.findByText('尚无本机提交记录。');
    fireEvent.click(screen.getByRole('button', { name: '向 Leader 提要求' }));
    const title = screen.getByLabelText('需求标题') as HTMLInputElement;
    fireEvent.change(title, { target: { value: '本机需求' } });
    fireEvent.change(screen.getByLabelText('原始需求与成功条件'), { target: { value: '保留原输入' } });
    fireEvent.click(screen.getByRole('button', { name: '提交到中心' }));
    await screen.findByText('无法核对本机提交回执，请先查看本机提交记录。');
    expect(title.value).toBe('本机需求');
    expect(screen.queryByRole('region', { name: '本次提交回执' })).toBeNull();
    expect(screen.queryByText('req-other')).toBeNull();
  });

  const original = { id: 'req_original', version: 1, title: '本机需求', body: '保留原输入',
    source_node_id: nodeSnapshot.node.id, created_at: '2026-12-05T00:00:00Z' };
  it.each([
    { reason: 'empty receipt', status: 201, receipt: {} },
    { reason: 'wrong node', status: 200, receipt: { ...original, id: 'req_other', source_node_id: 'node_other' } },
    { reason: 'same title but different body', status: 200, receipt: { ...original, body: '另一条需求' } },
  ])('keeps the draft and retries the original key after a successful HTTP response with $reason', async ({ status, receipt }) => {
    const posts: RequestInit[] = [];
    const key = (index: number) => new Headers(posts[index].headers).get('Idempotency-Key');
    vi.stubGlobal('fetch', vi.fn(async (url: string, init: RequestInit) => {
      if (url === '/api/v1/local/state') return Response.json({ ...nodeSnapshot, requirements: posts.length ? [original] : [] });
      if (url !== '/api/v1/local/requirements' || init.method !== 'POST') throw new Error('Unexpected request');
      posts.push(init);
      if (posts.length === 1) return Response.json(receipt, { status });
      return Response.json(key(1) === key(0) ? original : { ...original, id: 'req_duplicate' });
    }));
    render(<RunnerWorkspace />);
    await screen.findByText('尚无本机提交记录。');
    fireEvent.click(screen.getByRole('button', { name: '向 Leader 提要求' }));
    const title = screen.getByLabelText('需求标题') as HTMLInputElement;
    const body = screen.getByLabelText('原始需求与成功条件') as HTMLTextAreaElement;
    fireEvent.change(title, { target: { value: original.title } });
    fireEvent.change(body, { target: { value: original.body } });
    const submit = screen.getByRole('button', { name: '提交到中心' });
    fireEvent.click(submit);
    expect((await screen.findByRole('alert')).textContent).toContain('保持原文不变');
    expect(screen.queryByText('req_other')).toBeNull();
    expect(title.value).toBe(original.title);
    expect(body.value).toBe(original.body);
    expect(screen.queryByRole('region', { name: '本次提交回执' })).toBeNull();
    const history = await screen.findByRole('region', { name: '最新本机提交记录' });
    await within(history).findByText(original.id);
    expect(posts).toHaveLength(1);

    fireEvent.click(submit);
    const confirmed = await screen.findByRole('region', { name: '本次提交回执' });
    expect(posts).toHaveLength(2);
    expect(key(0)).toBeTruthy();
    expect(key(1)).toBe(key(0));
    expect(posts[1].body).toBe(posts[0].body);
    expect(within(confirmed).getByText(original.id)).toBeTruthy();
    expect(title.value).toBe('');
    expect(body.value).toBe('');
  });
});

it('shows scoped pools and associated Leader requirement without Owner operations', async () => {
  const client = new LocalClient();
  const snapshot = {...nodeSnapshot, workbench:{
    reviews:[{id:'cand',task_id: localRun.task_id,commit:'fixed',state:'reviewing'}],
    documents:[{id:'doc',requirement_id:'req',title:'已确认说明',version:2}],
    tests:[{id:'cand',task_id:localRun.task_id,commit:'fixed',passed:1,failed:2}]
  }};
  vi.spyOn(client, 'snapshot').mockResolvedValue(snapshot);
  render(<RunnerWorkspace client={client}/>);
  await screen.findByText('规范化问候姓名');
  openPage('审查池');
  expect(screen.getByText('评审结论：尚无记录')).toBeTruthy();
  openPage('文档');
  expect(screen.getByText('已确认说明')).toBeTruthy();
  openPage('测试中心');
  expect(screen.getByText('1 项通过 · 2 项失败')).toBeTruthy();
  openPage('向 Leader 提要求');
  expect(screen.getByLabelText('关联本机任务')).toBeTruthy();
  expect(screen.queryByRole('button',{name:'批准任务'})).toBeNull();
});

it('shows explicitly shared version only while Center state is current', async () => {
  const client = new LocalClient();
  const scoped = {...nodeSnapshot, workbench:{reviews:[],documents:[],tests:[],shared_documents:[{
    id:'doc_public_version',node_id:nodeSnapshot.node.id,version:1,digest:'f'.repeat(64),title:'共享资料',body:'明确授权正文'
  }]}};
  vi.spyOn(client,'snapshot').mockResolvedValueOnce(scoped).mockRejectedValueOnce(new Error('连接断开'));
  render(<RunnerWorkspace client={client}/>);
  await screen.findByText('规范化问候姓名');
  openPage('文档');
  expect(screen.getByText('明确授权正文')).toBeTruthy();
  fireEvent.click(screen.getByRole('button',{name:'刷新 ↻'}));
  await screen.findByText('无法确认当前共享权限，已隐藏共享正文。');
  expect(screen.queryByText('明确授权正文')).toBeNull();
});
