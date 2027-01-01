import { render,screen,fireEvent,waitFor } from '@testing-library/react';
import { beforeEach,afterEach,expect,it,vi } from 'vitest';
import type { NodeSnapshot } from '../../api.generated';
import { NodeTestsClient,type NodeTest,type NodeTestPage } from '../../api/nodeTests';
import { nodeSnapshot,localTask,localRun } from '../../test/nodeSnapshot';
import { RunnerOwnTests } from './RunnerOwnTests';
import { NodeOwnTestPermission } from '../NodeOwnTestPermission';
import { ApiClient } from '../../api/client';

const nodeID=nodeSnapshot.node.id;
const ownRun={...localRun,state:'succeeded',quiescent:true,finished_at:'2026-10-11T05:01:00Z'};
const stranger={...localTask,id:'foreign',title:'其他成员任务'};
const own:NodeSnapshot={...nodeSnapshot,tasks:[localTask,stranger],runs:[ownRun],workspace_access:{
  role:'node',project_id:'project',node_id:nodeID,capabilities:['read_own_tests','manage_own_tests']},
  ...{node_tests_supported:true}};
const record:NodeTest={id:'mine',node_id:nodeID,task_id:localTask.id,version:1,name:'本机回归',description:'说明',procedure:'执行本机检查',expected_result:'记录结果',enabled:true};
const page:NodeTestPage={permission:{node_id:nodeID,version:2,enabled:true},tests:[record],checks:[
  {task_id:localTask.id,run_id:ownRun.id,check_name:'check-own',commit:'a'.repeat(40),source:'run',state:'passed'},
  {task_id:stranger.id,run_id:'foreign-run',check_name:'foreign-check',commit:'b'.repeat(40),source:'run',state:'passed'},
]};
const refresh=()=>undefined;
beforeEach(()=>window.history.replaceState({},'','/#testing'));
afterEach(()=>{vi.restoreAllMocks();window.history.replaceState({},'','/');});

it('creates only a test definition for an actually claimed own task and binds only real own checks',async()=>{
 const client=new NodeTestsClient();vi.spyOn(client,'read').mockResolvedValue(page);
 const save=vi.spyOn(client,'save').mockImplementation(async(_node,_pv,_version,test)=>({...test,node_id:nodeID,version:1,evidence:{state:'pending'}}));
 render(<RunnerOwnTests snapshot={own} stale={false} receipts={<p>既有检查回执</p>} refresh={refresh} client={client}/>);
 await screen.findByRole('button',{name:/本机回归/});
 fireEvent.click(screen.getByRole('button',{name:'新增本机测试'}));
 expect(screen.queryByRole('option',{name:'其他成员任务'})).toBeNull();
 fireEvent.change(screen.getByLabelText('本人实际领取的任务'),{target:{value:localTask.id}});
 fireEvent.change(screen.getByLabelText('测试名称'),{target:{value:'新回归'}});
 fireEvent.change(screen.getByLabelText('操作步骤 / 测试过程'),{target:{value:'执行真实检查'}});
 fireEvent.change(screen.getByLabelText('预期结果 / 断言'),{target:{value:'符合预期'}});
 expect(screen.queryByRole('option',{name:/foreign-check/})).toBeNull();
 expect(screen.getByRole('option',{name:/check-own/})).toBeTruthy();
 fireEvent.change(screen.getByLabelText('真实本机检查回执'),{target:{value:JSON.stringify([ownRun.id,'','check-own'])}});
 expect(screen.queryByRole('button',{name:/立即执行|运行命令/})).toBeNull();
 fireEvent.click(screen.getByRole('button',{name:'保存本机测试'}));
 await waitFor(()=>expect(save).toHaveBeenCalledWith(nodeID,2,0,expect.objectContaining({task_id:localTask.id,name:'新回归',procedure:'执行真实检查',expected_result:'符合预期',run_id:ownRun.id,check_name:'check-own'})));
});

it('clears old evidence when changing test definition; stale or revoked reads do not show definitions',async()=>{
 const client=new NodeTestsClient();vi.spyOn(client,'read').mockResolvedValue({...page,tests:[{...record,run_id:ownRun.id,check_name:'check-own',evidence:{state:'passed',run_id:ownRun.id,check_name:'check-own'}}]});
 const save=vi.spyOn(client,'save').mockResolvedValue({...record,version:2,procedure:'修改步骤',evidence:{state:'pending'}});
 const view=render(<RunnerOwnTests snapshot={own} stale={false} receipts={null} refresh={refresh} client={client}/>);
 fireEvent.click(await screen.findByRole('button',{name:/本机回归/}));
 fireEvent.change(screen.getByLabelText('操作步骤 / 测试过程'),{target:{value:'修改步骤'}});
 expect(screen.getByText(/旧关联已清空/)).toBeTruthy();
 expect(screen.getByLabelText('真实本机检查回执')).toHaveProperty('value','');
 fireEvent.click(screen.getByRole('button',{name:'保存本机测试'}));
 await waitFor(()=>expect(save).toHaveBeenCalledWith(nodeID,2,1,expect.objectContaining({procedure:'修改步骤',run_id:undefined,check_name:undefined})));
 view.rerender(<RunnerOwnTests snapshot={{...own,workspace_access:{...own.workspace_access!,capabilities:[]}}} stale={false} receipts={null} refresh={refresh} client={client}/>);
 expect(screen.queryByText('本机回归')).toBeNull();
 expect(screen.getByText('本机测试权限未启用')).toBeTruthy();
});

it('does not call local tests endpoint for old or unauthorized Center',()=>{
 const client=new NodeTestsClient();const read=vi.spyOn(client,'read');
 render(<RunnerOwnTests snapshot={nodeSnapshot} stale={false} receipts={<p>既有检查回执</p>} refresh={refresh} client={client}/>);
 expect(screen.getByText(/当前中心尚未声明/)).toBeTruthy();
 expect(screen.getByText('既有检查回执')).toBeTruthy();
 expect(read).not.toHaveBeenCalled();
});

it.each(['#testing?id=fixed-receipt', '#testing?section=receipts', '#testing?section=own&id=fixed-receipt'])(
 'opens receipt navigation %s without loading the catalog, then allows a deliberate catalog switch', async hash=>{
  window.history.replaceState({},'',hash);
  const client=new NodeTestsClient();const read=vi.spyOn(client,'read').mockResolvedValue(page);
  render(<RunnerOwnTests snapshot={own} stale={false} receipts={<p>固定检查回执</p>} refresh={refresh} client={client}/>);
  expect(screen.getByRole('button',{name:'本机检查回执'}).getAttribute('aria-pressed')).toBe('true');
  expect(screen.getByText('固定检查回执')).toBeTruthy();
  expect(read).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button',{name:'我的测试条目'}));
  await screen.findByRole('button',{name:/本机回归/});
  expect(screen.queryByText('固定检查回执')).toBeNull();
  expect(window.location.hash).not.toContain('id=');
  expect(read).toHaveBeenCalledTimes(1);
 });

it('Owner permission changes are explicitly versioned, scoped and never performed during read',async()=>{
 const c=new ApiClient('owner-fixture'); const read=vi.spyOn(c,'read').mockResolvedValue({node_id:nodeID,version:0,enabled:true});
 const write=vi.spyOn(c,'write').mockResolvedValue({node_id:nodeID,version:1,enabled:false});
 render(<NodeOwnTestPermission node={nodeSnapshot.node} client={c} refresh={refresh} supported/>);
 expect(read).not.toHaveBeenCalled();expect(write).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole('button',{name:'读取节点测试权限'}));
 await screen.findByText('当前：已授权 · v0');
 fireEvent.click(screen.getByLabelText('允许该 Runner 管理自己的测试'));
 fireEvent.click(screen.getByRole('button',{name:'保存节点测试权限'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith(`/nodes/${nodeID}/tests/permission`,{expected_version:0,enabled:false},undefined,{},expect.any(Function)));
});

it('loads bounded execution pages separately from definitions and hides them on revoked or stale access',async()=>{
 const client=new NodeTestsClient();
 const catalog=vi.spyOn(client,'read').mockResolvedValue(page);
 const entry={id:'first',source:'run',task_id:localTask.id,node_id:nodeID,run_id:ownRun.id,commit:'a'.repeat(40),execution:'succeeded',result:'passed',checks:[{name:'First recorded check',passed:true,exit_code:0,output:'',duration_seconds:1}]};
 const history=vi.spyOn(client,'readExecutions').mockResolvedValueOnce({permission:page.permission,executions:[entry],next_cursor:'next'}).mockResolvedValueOnce({permission:page.permission,executions:[{...entry,id:'second',commit:'b'.repeat(40)}]});
 const view=render(<RunnerOwnTests snapshot={own} stale={false} receipts={null} refresh={refresh} client={client}/>);
 fireEvent.click(screen.getByRole('button',{name:'真实执行记录'}));
 await screen.findByRole('button',{name:'载入更多历史'});
 expect(history).toHaveBeenCalledWith(nodeID,'',expect.any(AbortSignal));
 const catalogCalls=catalog.mock.calls.length;
 fireEvent.click(screen.getByRole('button',{name:'载入更多历史'}));
 await waitFor(()=>expect(history).toHaveBeenCalledWith(nodeID,'next',expect.any(AbortSignal)));
 await screen.findByText('2 / 2 条真实记录');
 expect(catalog.mock.calls.length).toBe(catalogCalls);
 view.rerender(<RunnerOwnTests snapshot={own} stale={true} receipts={null} refresh={refresh} client={client}/>);
 expect(screen.queryByText('2 / 2 条真实记录')).toBeNull();
});
