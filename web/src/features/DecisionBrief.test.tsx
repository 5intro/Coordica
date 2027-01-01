import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { Blocks } from './Blocks';
import { decisionRecords } from './management';
import { ApiClient } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { localRun, localTask } from '../test/nodeSnapshot';
import type { Decision, Snapshot } from '../api.generated';

const make = (id:string,task:string):Decision=>({
 id,version:2,source_kind:'planning_run',source_id:'plan-'+id,source_version:3,document_version:1,authorization_version:1,
 kind:'architecture',evidence:'shared evidence',actions:['edit_goal','dismiss'],status:'open',resolution:'',
 brief:{question:'是否调整共享接口？',why:'现有授权不包含接口变更',options:[
   {action:'edit_goal',label:'调整接口',impact:'需后续明确授权'},
   {action:'dismiss',label:'保留现有接口',impact:'继续原方案'}],recommendation:'edit_goal',rationale:'减少长期迁移成本',related_task_ids:[task]}
});
afterEach(()=>window.history.replaceState({},'','#'));
it('groups only identical decision facts, hides ordinary execution waits, submits one fenced receipt and keeps task history',async()=>{
 const a=make('a','task-a'),b=make('b','task-b'),c={...make('c','task-c'),evidence:'different evidence'};
 const snapshot:Snapshot={...centerSnapshot,decisions:[a,b,c],tasks:[{...localTask,id:'task-a',title:'模块 A'},{...localTask,id:'task-b',title:'模块 B'},{...localTask,id:'task-c',title:'模块 C'},{...localTask,id:'offline',hold_reason:'offline'}],runs:[{...localRun,state:'lost',quiescent:false}]};
 expect(decisionRecords(snapshot)).toHaveLength(2);
 const client=new ApiClient('owner');const write=vi.spyOn(client,'write').mockResolvedValue({});
 const navigate=vi.fn();window.history.replaceState({},'','#blocks?id=decision%3Ab');
 const view=render(<Blocks snapshot={snapshot} client={client} refresh={vi.fn()} navigate={navigate}/>);
 const list=within(screen.getByRole('region',{name:'阻断列表'}));
 expect(list.getAllByRole('button')).toHaveLength(2);
 expect(list.queryByText(/失联/)).toBeNull();
 expect(screen.getByText('现有授权不包含接口变更')).toBeTruthy();
 expect(screen.getByText(/减少长期迁移成本/)).toBeTruthy();
 fireEvent.click(screen.getByRole('button',{name:'模块 B →'}));
 expect(navigate).toHaveBeenCalledWith('tasks','task-b');
 fireEvent.click(screen.getByRole('button',{name:'调整接口（Leader 推荐）'}));
 fireEvent.change(screen.getByLabelText('决策证据'),{target:{value:'Owner agrees'}});
 fireEvent.click(screen.getByRole('button',{name:'提交决策处理'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/decisions/group/resolve',{
  members:[{id:'a',expected_version:2,expected_source_version:3},{id:'b',expected_version:2,expected_source_version:3}],action:'edit_goal',evidence:'Owner agrees'
 }));
 view.rerender(<Blocks snapshot={{...snapshot,decisions:[{...a,version:3,status:'resolved',resolution:'Owner agrees'},{...b,version:3,status:'resolved',resolution:'Owner agrees'},c]}} client={client} refresh={vi.fn()} navigate={navigate}/>);
 expect(screen.getByText(/处理：Owner agrees/)).toBeTruthy();
 expect(write).toHaveBeenCalledTimes(1);
});
