import { fireEvent,render,screen,within } from '@testing-library/react';
import { afterEach,expect,it,vi } from 'vitest';
import type { TestExecution } from '../../api.generated';
import { ApiClient } from '../../api/client';
import { centerSnapshot } from '../../test/connectionInfo';
import { localTask } from '../../test/nodeSnapshot';
import { TestExecutionHistory } from './TestExecutionHistory';

afterEach(()=>window.history.replaceState({},'','#'));
const sample=(id:string,source:string,node:string,result:string):TestExecution=>({
 id,source,task_id:'task-'+id,node_id:node,commit:'a'.repeat(40),execution:'succeeded',result,
 started_at:'2027-01-01T01:00:00Z',completed_at:'2027-01-01T01:01:00Z',checks:[{name:'unit',passed:result==='passed',exit_code:result==='passed'?0:1,output:'stored real output',duration_seconds:1}]
});
it('reads existing evidence once, filters actual source/host/task/SHA/date/result, and does not infer acceptance',async()=>{
 const client=new ApiClient('owner');const read=vi.spyOn(client,'read').mockResolvedValue([
  sample('a','candidate_validation','center','passed'),sample('b','suite','center','failed'),
  {...sample('c','node_delivery','n1','passed'),checks:[{name:'node test',passed:true,exit_code:0,output:'',duration_seconds:1}]}
 ]);
 const write=vi.spyOn(client,'write');
 const snapshot={...centerSnapshot,tasks:[{...localTask,id:'task-a',title:'候选 A'},{...localTask,id:'task-b',title:'套件 B'},{...localTask,id:'task-c',title:'节点 C'}]};
 render(<TestExecutionHistory client={client} snapshot={snapshot} active/>);
 await screen.findByText('3 / 3 条真实记录');
 const list=within(screen.getByLabelText('真实测试列表'));
 expect(list.getAllByRole('button')).toHaveLength(3);
 fireEvent.change(screen.getByLabelText('测试来源'),{target:{value:'suite'}});
 expect(list.getAllByRole('button')).toHaveLength(1);
 expect(screen.getByText('需求验收')).toBeTruthy();
 expect(screen.getByText('合并状态')).toBeTruthy();
 expect(screen.getByText('stored real output')).toBeTruthy();
 fireEvent.change(screen.getByLabelText('测试结果'),{target:{value:'passed'}});
 expect(screen.getByText('0 / 3 条真实记录')).toBeTruthy();
 fireEvent.change(screen.getByLabelText('测试来源'),{target:{value:''}});
 fireEvent.change(screen.getByLabelText('执行主机'),{target:{value:'n1'}});
 fireEvent.change(screen.getByLabelText('任务、提交或记录'),{target:{value:'节点 C aaaa'}});
 expect(screen.getByText('1 / 3 条真实记录')).toBeTruthy();
 expect(screen.getByText(/节点原始输出不上传 Center/)).toBeTruthy();
 fireEvent.change(screen.getByLabelText('日期从'),{target:{value:'2027-01-02'}});
 expect(screen.getByText('0 / 3 条真实记录')).toBeTruthy();
 expect(read).toHaveBeenCalledExactlyOnceWith('/tests/executions');
 expect(write).not.toHaveBeenCalled();
});

it('shows external CI as a fixed-context reference, not local test counts or acceptance',async()=>{
 const client=new ApiClient('owner');
 const hash='a'.repeat(40);
 vi.spyOn(client,'read').mockResolvedValue([{...sample('ref','external_ci','','unknown'),execution:'external_observed',checks:[],external_ci:{repository:'example/repo',check_id:17,app_id:24,context:'unit',observed_state:'success',url:`https://github.com/example/repo/commit/${hash}/checks`,scope:'仅该检查上下文',observed_at:'2027-01-01T01:01:00Z'}}]);
 render(<TestExecutionHistory client={client} snapshot={centerSnapshot} active/>);
 await screen.findByText('外部上下文：success（非本地测试）');
 expect(screen.getByText('仅该检查上下文')).toBeTruthy();
 expect(screen.getAllByText(/证据不足，不能判定通过/).length).toBeGreaterThan(0);
 expect(screen.getByText('GitHub 固定提交检查')).toBeTruthy();
});
