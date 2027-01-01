import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { beforeEach, afterEach, expect, it, vi } from 'vitest';
import { App } from '../App';
import { ApiError } from '../api/client';
import { LocalClient } from '../api/localClient';
import type { NodeSnapshot } from '../api.generated';
import { localTask, localRun, nodeSnapshot } from '../test/nodeSnapshot';
import { RunnerWorkspace } from './RunnerWorkspace';
import { boundQueue, runnerTaskStatus } from './runnerState';

beforeEach(() => { window.history.replaceState(null, '', '/'); vi.spyOn(window,'scrollTo').mockImplementation(() => {}); });
afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); });

const unclaimed = { ...localTask,id:'task_unclaimed',title:'未实际领取任务',state:'ready',
  work_share_id:'share',assigned_node_id:nodeSnapshot.node.id,current_run_id:'',generation:0 };
const assigned = { ...unclaimed, id:'task_assigned',title:'本机已领取任务',state:'executing',current_run_id:'run_assigned',generation:1 };
const assignedRun = {...localRun,id:assigned.current_run_id,task_id:assigned.id};
const ready = {...nodeSnapshot,claimed_pools_scoped:true,assigned_task_ids:[assigned.id],tasks:[localTask,assigned],runs:[localRun,assignedRun],
  workbench:{reviews:[],documents:[],tests:[],claimed_requirements:[]}};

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

it('does not expose merely assigned tasks before an actual own Run', async () => {
  expect(boundQueue(ready)).toEqual([]);
  const notClaimed={...ready,tasks:[unclaimed],assigned_task_ids:[unclaimed.id]};
  expect(boundQueue(notClaimed)).toEqual([]);
  for(const patch of [{state:'draft'},{state:'cancelled'},{generation:1},{approved_version:0},{current_candidate_id:'candidate'},{current_run_id:'run'}]) {
    expect(boundQueue({...notClaimed,tasks:[{...unclaimed,...patch}]})).toEqual([]);
  }
  expect(runnerTaskStatus(localTask, ready, false)).toBe('已领取 · 执行待核对');
  expect(runnerTaskStatus(localTask, {...ready,runs:[{...localRun,generation:2},assignedRun]},false)).toBe('当前执行待核对');
  expect(runnerTaskStatus(assigned,ready,true)).toContain('待核对');
  start(notClaimed);
  await screen.findByRole('heading',{name:ready.node.name});
  expect(screen.queryByText(unclaimed.title)).toBeNull();
  expect(screen.getByLabelText('任务池本机可见记录数').textContent).toBe('0');
  click('任务池');
  expect(screen.queryByText(unclaimed.title)).toBeNull();
});

it('prefills by task ID, holds the draft after reassignment and never silently submits it unlinked', async () => {
  const { read, post } = start(ready);
  await screen.findByText(assigned.title);
  click('任务池');
  click(new RegExp(assigned.title));
  click('关联此任务提需求');
  expect(screen.getByLabelText('关联本机任务')).toHaveProperty('value', assigned.id);
  fireEvent.change(screen.getByLabelText('需求标题'), { target: { value: '关联需求' } });
  fireEvent.change(screen.getByLabelText('原始需求与成功条件'), { target: { value: '保留正文' } });
  read.mockResolvedValue({ ...ready, assigned_task_ids: [], tasks: [localTask], runs:[localRun] });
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

it('opens exact Runner receipt links with the own-test catalog enabled and never substitutes an unknown record', async () => {
  const reviews = ['first', 'second'].map(id => ({ id, task_id:localTask.id, commit:'fixed-'+id,state:'reviewing'}));
  const tests = reviews.map(({id,task_id,commit})=>({id,task_id,commit,passed:1,failed:0}));
  const state:NodeSnapshot={...ready,node_tests_supported:true,workspace_access:{role:'node',node_id:ready.node.id,project_id:'project',
    capabilities:['read_assigned_tasks','read_own_runs','read_own_receipts','read_own_tests','manage_own_tests']},
    workbench:{...ready.workbench,reviews,tests}};
  const {read}=start(state);
  await screen.findByText(assigned.title);
  click('审查池');
  fireEvent.change(screen.getByLabelText('筛选本机记录'),{target:{value:'first'}});
  click('查看此候选的测试回执');
  expect(screen.getByRole('button',{name:'本机检查回执'}).getAttribute('aria-pressed')).toBe('true');
  expect(within(screen.getByRole('complementary',{name:'本机记录详情'})).getByText('fixed-first')).toBeTruthy();
  act(()=>{window.history.pushState({},'','#testing?id=foreign');window.dispatchEvent(new Event('coordica-route'));});
  expect(screen.getByText(/所选记录已不可用/)).toBeTruthy();
  expect(within(screen.getByRole('complementary',{name:'本机记录详情'})).queryByText('fixed-second')).toBeNull();
  read.mockResolvedValue({...state,workspace_access:{...state.workspace_access!,capabilities:['read_own_tests']}});
  refresh();
  await screen.findByText("当前节点没有此页面的读取权限");
  expect(screen.queryByText('fixed-first')).toBeNull();
  expect(screen.queryByText('fixed-second')).toBeNull();
});

it('shows unconfirmed stops and read-only Agent choices separately from capability reports', async () => {
  const { post } = start({ ...ready, runs: [{ ...localRun, state: 'failed', quiescent: false },assignedRun],
    node: { ...ready.node, scheduling_configured: true, tools: [
      { tool: 'dsh', enabled: true, implement: true, review: false, model: 'fixture-a', reasoning_effort: 'high' },
      { tool: 'other', enabled: false, implement: false, review: false },
    ] } });
  await screen.findByText(assigned.title);
  click('阻断池');
  expect(screen.queryByText('原执行尚未确认停止')).toBeNull();
  click('Agent 管理');
  expect(screen.getByText('模型 · fixture-a')).toBeTruthy();
  expect(screen.getByText('思考强度 · high')).toBeTruthy();
  expect(screen.getByText('调度权限 · 开发')).toBeTruthy();
  expect(screen.getByText('未收到工具报告')).toBeTruthy();
  expect(screen.queryByRole('button', { name: /保存|批准|撤销|派发/ })).toBeNull();
  expect(post).not.toHaveBeenCalled();
});

it('uses shared hash routing for a Runner deep link, dock navigation and browser back', async () => {
  window.history.replaceState({}, '', '#tasks?id=task_assigned');
  start(ready);
  const detail = await screen.findByRole('complementary', {name:'本机记录详情'});
  expect(within(detail).getByRole('heading',{name:assigned.title})).toBeTruthy();
  click('需求池');
  expect(window.location.hash).toMatch(/^#requirements/);
  window.history.back();
  await screen.findByRole('heading',{name:assigned.title});
  expect(window.location.hash).toBe('#tasks?id=task_assigned');
  expect(screen.queryByRole('button',{name:'新建任务 ＋'})).toBeNull();
  expect(screen.queryByRole('button',{name:'批准任务'})).toBeNull();
});

it('does not enter an Owner-only route from a Runner URL', async () => {
  window.history.replaceState({}, '', '#initialization?id=owner-only');
  start(ready);
  await screen.findByRole('heading',{name:ready.node.name});
  expect(screen.queryByRole('heading', {name:'项目准备'})).toBeNull();
  expect(screen.queryByLabelText('Owner token')).toBeNull();
  click('需求池');
  click('总览');
  expect(window.location.hash).toBe('#overview');
});

it('shared overview is scoped by server role capabilities instead of raw array counts', async () => {
  const state: NodeSnapshot = {...ready,
    requirements:[{id:'secret-requirement',title:'不可展示需求',body:'不可展示正文',source_node_id:ready.node.id,version:1,created_at:''}],
    workspace_access:{role:'node',project_id:'fixture-project',node_id:ready.node.id,capabilities:['read_own_capabilities']},
  };
  const {post}=start(state);
  await screen.findByRole('heading',{name:ready.node.name});
  expect(screen.queryByText('不可展示需求')).toBeNull();
  expect(screen.queryByText(assigned.title)).toBeNull();
  expect(screen.queryByRole('button',{name:'新需求'})).toBeNull();
  expect(screen.getByLabelText('任务池本机可见记录数').textContent).toBe('—');
  expect(screen.getByLabelText('需求池本机可见记录数').textContent).toBe('—');
  expect(screen.getByText('未授权读取任务记录')).toBeTruthy();
  expect(post).not.toHaveBeenCalled();
});

it('overview counts actual claimed requirement versions, not standalone own submissions', async () => {
 const state:NodeSnapshot={...ready,requirements:[{id:'submitted-1',title:'本人提交回执',body:'正文',version:1,created_at:'',source_node_id:ready.node.id}],
  workbench:{...ready.workbench,claimed_requirements:[{task_id:assigned.id,run_id:assignedRun.id,requirement_id:'claimed-1',content_revision:2,state:'active',title:'领取需求',body:'领取固定正文'}]}};
 start(state);
 await screen.findByRole('heading',{name:ready.node.name});
 expect(screen.getByLabelText('需求池本机可见记录数').textContent).toBe('1');
 click('需求池');
 expect(screen.getByText('领取固定正文')).toBeTruthy();
 expect(screen.queryByText('本人提交回执')).toBeNull();
});
