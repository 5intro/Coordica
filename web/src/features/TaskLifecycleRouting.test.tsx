import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ApiClient } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { localTask, localRun, nodeSnapshot } from '../test/nodeSnapshot';
import { TaskForm } from './TaskForm';
import { TaskRouting, type RoutingSnapshot } from './TaskRouting';
import type { Snapshot } from '../api.generated';

const one = { ...nodeSnapshot.node, id: 'first', name: '同名节点' };
const two = { ...one, id: 'second' };
const project = {...centerSnapshot.project!, publication: {mode:'github',required_checks:['ci'],delivery_mode:'node'}};
const snapshot: Snapshot & RoutingSnapshot = { ...centerSnapshot, project, nodes: [one, two], task_lifecycle_routing: true };
const refresh = () => undefined;

it('saves ordinary draft node roles by unique ID and keeps normal retry limits', async () => {
  const client = new ApiClient('fixture');
  const write = vi.spyOn(client, 'write').mockResolvedValue({ id: 'new' });
  const { container } = render(<TaskForm snapshot={snapshot} nodes={[one,two]} tasks={[]} requirements={[]} client={client} refresh={refresh} onCreated={refresh} onCancel={refresh} />);
  fireEvent.change(screen.getByLabelText('开发主责节点'), { target: {value: 'second'} });
  fireEvent.change(screen.getByLabelText('复核节点'), { target: {value: 'first'} });
  fireEvent.change(screen.getByLabelText('合并节点'), { target: {value: 'second'} });
  expect(within(screen.getByLabelText('开发主责节点')).getAllByRole('option').some(o => o.textContent?.includes('first'))).toBe(true);
  fireEvent.change(screen.getByLabelText('任务标题'), { target: {value: 'Task'} });
  fireEvent.change(screen.getByLabelText('目标与非目标'), { target: {value:'Goal'} });
  fireEvent.change(screen.getByLabelText('可观察验收条件'), { target: {value: 'Pass'} });
  fireEvent.change(container.querySelector('[name="tool"]')!, { target: {value:'codex'} });
  fireEvent.change(container.querySelector('[name="paths"]')!, { target: {value:'src/**'} });
  fireEvent.click(screen.getByRole('button', {name:'保存草稿'}));
  await waitFor(() => expect(write).toHaveBeenCalledWith('/tasks', expect.objectContaining({
    development_node_id: 'second', review_node_id: 'first', merge_node_id: 'second', max_retries: 2, max_repairs: 2,
  })));
});

it('makes node changes explicit and preserves other role IDs', async () => {
  const client = new ApiClient('fixture');
  const write = vi.spyOn(client, 'write').mockResolvedValue({});
  const task = {...localTask, state:'ready', current_run_id:'', current_candidate_id:'', development_node_id:'first', review_node_id:'second' };
  render(<TaskRouting task={task} snapshot={snapshot} client={client} refresh={refresh}/>);
  expect((within(screen.getByLabelText('开发主责节点')).getByRole('option', {name:/未指定/}) as HTMLOptionElement).disabled).toBe(true);
  fireEvent.change(screen.getByLabelText('开发主责节点'), {target:{value:'second'}});
  fireEvent.change(screen.getByLabelText('换机或职责调整原因'), {target:{value:'交接已核对'}});
  fireEvent.click(screen.getByRole('button', {name:'确认节点职责变更'}));
  await waitFor(() => expect(write).toHaveBeenCalledWith(`/tasks/${task.id}/routing`, {
    expected_version:task.version,development_node_id:'second',review_node_id:'second',merge_node_id:'',reason:'交接已核对',
  }));
});

it('does not permit replacement while execution is current', () => {
  const task = {...localTask, current_run_id:'active', development_node_id:'first'};
  render(<TaskRouting task={task} snapshot={snapshot} client={new ApiClient('fixture')} refresh={refresh}/>);
  expect(screen.queryByRole('button',{name:'确认节点职责变更'})).toBeNull();
});

it('allows an old pilot to migrate after exact stopped history and cleared current links', async()=>{
 const c = new ApiClient('fixture'); const write = vi.spyOn(c,'write').mockResolvedValue({});
 const task = {...localTask,state:'executing',hold_reason:'paused',current_run_id:'',current_candidate_id:'',codex_pilot_node_id:'first',generation:1};
 const stopped = {...localRun,task_id:task.id,node_id:'first',state:'stopped',quiescent:true};
 render(<TaskRouting task={task} snapshot={{...snapshot,runs:[stopped]}} client={c} refresh={refresh}/>);
 expect(screen.getByText(/迁移为普通定向任务/)).toBeTruthy();
 fireEvent.change(screen.getByLabelText('开发主责节点'),{target:{value:'second'}});
 fireEvent.change(screen.getByLabelText('换机或职责调整原因'),{target:{value:'原运行已停止'}});
 fireEvent.click(screen.getByRole('button',{name:'确认节点职责变更'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith(`/tasks/${task.id}/routing`,expect.objectContaining({development_node_id:'second'})));
});

it('refuses to migrate with a lost non-quiescent historical Run even without current link',()=>{
 const task = {...localTask,current_run_id:'',current_candidate_id:'',codex_pilot_node_id:'first'};
 const lost = {...localRun,task_id:task.id,state:'lost',quiescent:false};
 render(<TaskRouting task={task} snapshot={{...snapshot,runs:[lost]}} client={new ApiClient('fixture')} refresh={refresh}/>);
 expect(screen.getByText(/未确认静止的历史执行/)).toBeTruthy();
 expect(screen.queryByRole('button',{name:'确认节点职责变更'})).toBeNull();
});

it('allows explicit Center merge role in ordinary draft and existing role edits', async () => {
 const c = new ApiClient('fixture'); const write = vi.spyOn(c,'write').mockResolvedValue({});
 const center = {...snapshot, project: {...project, publication: {...project.publication,delivery_mode:'center'}}};
 const task = {...localTask, state:'ready', current_run_id:'', current_candidate_id:'', development_node_id:'first', merge_node_id:'center'};
 render(<TaskRouting task={task} snapshot={center} client={c} refresh={refresh}/>);
 expect((screen.getByLabelText('合并节点') as HTMLSelectElement).value).toBe('center');
 expect(within(screen.getByLabelText('合并节点')).getByRole('option',{name:'Center（中心代合并）'})).toBeTruthy();
 expect(within(screen.getByLabelText('合并节点')).getAllByRole('option').map(option => (option as HTMLOptionElement).value)).toEqual(['','center']);
 fireEvent.change(screen.getByLabelText('复核节点'),{target:{value:'second'}});
 fireEvent.change(screen.getByLabelText('换机或职责调整原因'),{target:{value:'明确复核职责'}});
 fireEvent.click(screen.getByRole('button',{name:'确认节点职责变更'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith(`/tasks/${task.id}/routing`,expect.objectContaining({development_node_id:'first',review_node_id:'second',merge_node_id:'center'})));
});

it('excludes explicit Center and other nodes in node-autonomous mode', () => {
 const task = {...localTask,state:'ready', current_run_id:'', current_candidate_id:'', development_node_id:'first'};
 render(<TaskRouting task={task} snapshot={snapshot} client={new ApiClient('fixture')} refresh={refresh}/>);
 expect(within(screen.getByLabelText('合并节点')).getAllByRole('option').map(option => (option as HTMLOptionElement).value)).toEqual(['','first']);
});

it('lets an ordinary draft explicitly designate Center without an extra Runner', async () => {
 const c = new ApiClient('fixture'); const write = vi.spyOn(c,'write').mockResolvedValue({id:'new'});
 const center = {...snapshot, project:{...project,publication:{...project.publication,delivery_mode:'center'}}};
 const {container}=render(<TaskForm snapshot={center} nodes={[one,two]} tasks={[]} requirements={[]} client={c} refresh={refresh} onCreated={refresh} onCancel={refresh}/>);
 fireEvent.change(screen.getByLabelText('开发主责节点'),{target:{value:'second'}});
 fireEvent.change(screen.getByLabelText('合并节点'),{target:{value:'center'}});
 fireEvent.change(screen.getByLabelText('任务标题'),{target:{value:'Task'}});
 fireEvent.change(screen.getByLabelText('目标与非目标'),{target:{value:'Goal'}});
 fireEvent.change(screen.getByLabelText('可观察验收条件'),{target:{value:'Pass'}});
 fireEvent.change(container.querySelector('[name="tool"]')!,{target:{value:'codex'}});
 fireEvent.change(container.querySelector('[name="paths"]')!,{target:{value:'src/**'}});
 fireEvent.click(screen.getByRole('button',{name:'保存草稿'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/tasks',expect.objectContaining({development_node_id:'second',merge_node_id:'center'})));
});
