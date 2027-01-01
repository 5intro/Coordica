import {fireEvent,render,screen,waitFor} from '@testing-library/react';
import {expect,it,vi} from 'vitest';
import type {Initialization,Snapshot,WorkShare} from '../api.generated';
import {ApiClient} from '../api/client';
import {centerSnapshot} from '../test/connectionInfo';
import {localTask} from '../test/nodeSnapshot';
import {emptyGoal} from './Planning';
import {ContinuousPlanning} from './ContinuousPlanning';

const share:WorkShare={id:'share-one',title:'渲染模块',version:4,node_id:'node-one',confirmed:true,created_at:'',updated_at:''};
const initial={status:'initialized',approved_version:3,version:3,digest:'baseline',approved_digest:'baseline'} as Initialization;
const task={...localTask,id:'predecessor',title:'已批准前置',work_share_id:share.id,authorization_version:2,state:'integrated',current_run_id:''};
const snapshot:Snapshot={...centerSnapshot,work_shares:[share],initialization:initial,
 project:{...centerSnapshot.project!,policy_version:6,test_policy_version:7},
 planning_document:{...emptyGoal,status:'admitted',version:5,authorization_version:8,approved_version:5,approved_authorization_version:8,admitted_document_version:5,admitted_authorization_version:8,requirement_ids:['r-one']},
 requirements:[{id:'r-one',title:'下阶段验收',body:'fixture',version:4,content_revision:3,created_at:''}],tasks:[task]};
const current={work_share_id:share.id,version:0,enabled:false,node_id:share.node_id};
const noop=()=>undefined;
async function start(client:ApiClient,row=current){
 vi.spyOn(client,'read').mockResolvedValue([{authorization:row,status:row.enabled?'offline':'unauthorized',reason:'中心报告具体原因',next_step:'等原机',eligible_requirement_ids:['r-one'],eligible_predecessor_task_ids:['predecessor']}]);
 const write=vi.spyOn(client,'write').mockResolvedValue({});
 render(<ContinuousPlanning snapshot={snapshot} client={client} refresh={noop}/>);
 fireEvent.click(screen.getByRole('button',{name:'查看持续规划'}));
 await screen.findByText('中心报告具体原因');
 return write;
}
function fill(){
 fireEvent.click(screen.getByRole('checkbox',{name:/下阶段验收/}));
 fireEvent.click(screen.getByRole('checkbox',{name:/已批准前置/}));
 fireEvent.change(screen.getByLabelText(/^允许路径/),{target:{value:'src/render/**'}});
 fireEvent.change(screen.getByLabelText(/^Owner 确认生效/),{target:{value:'前置通过后完善下一阶段'}});
 fireEvent.change(screen.getByLabelText('批准或撤销原因'),{target:{value:'明确确认原机职责'}});
}
it('only submits explicit versioned authorization with selected requirements, predecessor authority and paths',async()=>{
 const client=new ApiClient('owner');
 const write=await start(client);
 expect(write).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole('button',{name:'确认持续规划授权'}));
 fill();
 vi.spyOn(window,'confirm').mockReturnValue(false);
 fireEvent.click(screen.getByRole('button',{name:'确认生效'}));
 expect(write).not.toHaveBeenCalled();
 vi.spyOn(window,'confirm').mockReturnValue(true);
 fireEvent.click(screen.getByRole('button',{name:'确认生效'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/continuous-planning/share-one',{
   expected_version:0,enabled:true,expected_work_share_version:4,expected_node_id:'node-one',
   expected_goal_version:5,expected_goal_authorization_version:8,expected_baseline_version:3,expected_baseline_digest:'baseline',
   expected_policy_version:6,expected_test_policy_version:7,
   expected_requirement_revisions:{'r-one':3},expected_predecessor_authorization_versions:{predecessor:2},
   requirement_ids:['r-one'],allowed_paths:['src/render/**'],predecessor_task_ids:['predecessor'],
   rules:'前置通过后完善下一阶段',reason:'明确确认原机职责'
 }));
 expect(write).toHaveBeenCalledTimes(1);
});
it('fences stale observed share and goal rather than silently retargeting a saved draft',async()=>{
 const client=new ApiClient('owner');
 vi.spyOn(client,'read').mockResolvedValue([{authorization:current,status:'unauthorized',reason:'尚未授权',next_step:'核对',eligible_requirement_ids:['r-one'],eligible_predecessor_task_ids:['predecessor']}]);
 const write=vi.spyOn(client,'write');
 const view=render(<ContinuousPlanning snapshot={snapshot} client={client} refresh={noop}/>);
 fireEvent.click(screen.getByRole('button',{name:'查看持续规划'}));
 fireEvent.click(await screen.findByRole('button',{name:'确认持续规划授权'}));
 fill();
 view.rerender(<ContinuousPlanning snapshot={{...snapshot,work_shares:[{...share,version:5,node_id:'node-other'}]}} client={client} refresh={noop}/>);
 expect(screen.getByText(/已观察的目标、基线、份额或需求授权版本变化/)).toBeTruthy();
 expect(screen.getByRole<HTMLButtonElement>('button',{name:'确认生效'}).disabled).toBe(true);
 expect(write).not.toHaveBeenCalled();
});
it('read-only Leader activity displays bounded state and original run without a mutation',async()=>{
 const client=new ApiClient('owner');
 vi.spyOn(client,'read').mockResolvedValue([{authorization:{...current,enabled:true,version:2,rules:'规则',allowed_paths:['src/**']},status:'offline',reason:'原机等待',next_step:'恢复连接',run_id:'planning-1',remaining_requirement_ids:['r-one']}]);
 const write=vi.spyOn(client,'write');
 render(<ContinuousPlanning snapshot={snapshot} client={client} refresh={noop} readOnly/>);
 fireEvent.click(screen.getByRole('button',{name:'查看持续规划'}));
 expect(await screen.findByText('原机等待')).toBeTruthy();
 expect(screen.getByText(/待覆盖：下阶段验收/)).toBeTruthy();
 expect(screen.getByRole('link',{name:'查看原规划回执 →'}).getAttribute('href')).toContain('planning-1');
 expect(screen.queryByRole('button',{name:'核对并修订授权'})).toBeNull();
 expect(write).not.toHaveBeenCalled();
});
it('revokes explicitly using only the existing authorization version, not new goal or scope',async()=>{
 const client=new ApiClient('owner');
 const write=await start(client,{...current,enabled:true,version:2});
 fireEvent.click(screen.getByRole('button',{name:'核对并修订授权'}));
 fireEvent.change(screen.getByLabelText('批准或撤销原因'),{target:{value:'停止持续规划'}});
 vi.spyOn(window,'confirm').mockReturnValue(true);
 fireEvent.click(screen.getByRole('button',{name:'撤销持续规划授权'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/continuous-planning/share-one',{expected_version:2,enabled:false,reason:'停止持续规划'}));
});
it('loads immutable history only when opened and does not treat history as new authority',async()=>{
 const client=new ApiClient('owner');
 const read=vi.spyOn(client,'read').mockImplementation(async (path:string)=>{
  if(path==='/continuous-planning')return [{authorization:{...current,enabled:true,version:2,rules:'当前规则'},status:'offline',reason:'当前状态',next_step:'等待'}] as never;
  if(path==='/continuous-planning/share-one/history')return [{...current,version:2,enabled:true,rules:'当前规则',reason:'当前批准'},{...current,version:1,enabled:false,rules:'旧规则',reason:'旧撤销'}] as never;
  throw Error('unexpected history route');
 });
 const write=vi.spyOn(client,'write');
 render(<ContinuousPlanning snapshot={snapshot} client={client} refresh={noop} readOnly/>);
 fireEvent.click(screen.getByRole('button',{name:'查看持续规划'}));
 await screen.findByText('当前状态');
 expect(read).toHaveBeenCalledTimes(1);
 const details=screen.getByText('规划授权版本历史').closest('details')!;
 details.open=true;
 fireEvent(details,new Event('toggle'));
 expect(await screen.findByText('原因：旧撤销')).toBeTruthy();
 expect(read).toHaveBeenCalledWith('/continuous-planning/share-one/history',expect.any(AbortSignal));
 expect(write).not.toHaveBeenCalled();
});
it('refresh keeps draft visible but refuses approval after the exact existing authorization version changes',async()=>{
 const client=new ApiClient('owner');
 const read=vi.spyOn(client,'read').mockResolvedValue([{authorization:current,status:'unauthorized',reason:'原先未授权',next_step:'确认',eligible_requirement_ids:['r-one'],eligible_predecessor_task_ids:['predecessor']}]);
 const write=vi.spyOn(client,'write');
 render(<ContinuousPlanning snapshot={snapshot} client={client} refresh={noop}/>);
 fireEvent.click(screen.getByRole('button',{name:'查看持续规划'}));
 fireEvent.click(await screen.findByRole('button',{name:'确认持续规划授权'}));
 fill();
 read.mockResolvedValue([{authorization:{...current,enabled:true,version:2,rules:'另一确认'},status:'offline',reason:'另一次确认已生效',next_step:'等待原机',eligible_requirement_ids:['r-one'],eligible_predecessor_task_ids:['predecessor']}]);
 fireEvent.click(screen.getByRole('button',{name:'刷新持续规划状态'}));
 await screen.findByText('另一次确认已生效');
 expect(screen.getByDisplayValue('前置通过后完善下一阶段')).toBeTruthy();
 expect(screen.getByRole<HTMLButtonElement>('button',{name:'确认生效'}).disabled).toBe(true);
 expect(write).not.toHaveBeenCalled();
});
it('retains orphaned historical grants and can only revoke, never authorize a missing share',async()=>{
 const client=new ApiClient('owner');
 vi.spyOn(client,'read').mockResolvedValue([{authorization:{...current,enabled:true,version:4,rules:'旧授权'},status:'planning_share_changed',reason:'原份额已变化',next_step:'撤销历史授权'}]);
 const write=vi.spyOn(client,'write').mockResolvedValue({});
 render(<ContinuousPlanning snapshot={{...snapshot,work_shares:[],work_share_routing:true}} client={client} refresh={noop}/>);
 fireEvent.click(screen.getByRole('button',{name:'查看持续规划'}));
 await screen.findByText(/已不在当前份额列表/);
 expect(screen.getByText('历史授权规则（不可作为当前规划依据）')).toBeTruthy();
 fireEvent.click(screen.getByRole('button',{name:'核对并修订授权'}));
 expect(screen.getByRole<HTMLButtonElement>('button',{name:'确认生效'}).disabled).toBe(true);
 fireEvent.change(screen.getByLabelText('批准或撤销原因'),{target:{value:'撤销旧授权'}});
 vi.spyOn(window,'confirm').mockReturnValue(true);
 fireEvent.click(screen.getByRole('button',{name:'撤销持续规划授权'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/continuous-planning/share-one',{expected_version:4,enabled:false,reason:'撤销旧授权'}));
});
