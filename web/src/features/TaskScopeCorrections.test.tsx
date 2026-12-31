import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ApiClient } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { localTask } from '../test/nodeSnapshot';
import { Tasks } from './Tasks';
import { scopeLines } from './taskScopeInput';

it('locates an old invalid draft and corrects only the pending scope while paused', async () => {
 const client=new ApiClient('fixture');
 const task={...localTask,state:'draft',approved_version:0,current_run_id:'',current_candidate_id:'',generation:0,allowed_paths:['src/**','tests/widget*.test.ts']};
 const message='第 2 行 "tests/widget*.test.ts"：不支持文件名或中间目录通配符，请列出具体文件，或选择已授权的专用目录/**。';
 const write=vi.spyOn(client,'write').mockResolvedValue({...task,version:task.version+1,allowed_paths:['src/**','tests/widget.test.ts']});
 const snapshot={...centerSnapshot,project:{...centerSnapshot.project!,paused:true},tasks:[task],
 task_scope_issues:{[task.id]:{category:'syntax',line:2,path:task.allowed_paths[1],message}}};
 const view=render(<Tasks snapshot={snapshot} client={client} refresh={()=>undefined}/>);
 expect(screen.getByText(message,{exact:false})).toBeTruthy();
 expect(screen.getByRole('button',{name:'批准执行'})).toHaveProperty('disabled',true);
 expect(screen.getByText('任务契约：未批准')).toBeTruthy();
 expect(screen.getByText('当前派发：项目调度暂停（不能领取）')).toBeTruthy();
 fireEvent.click(screen.getByRole('button',{name:'调整范围'}));
 fireEvent.change(screen.getByLabelText(/完整允许路径/),{target:{value:'src/**\r\ntests/widget.test.ts'}});
 fireEvent.change(screen.getByLabelText('变更理由'),{target:{value:'具体文件'}});
 fireEvent.click(screen.getByRole('button',{name:'保存草稿范围'}));
 await waitFor(()=>expect(write).toHaveBeenCalledExactlyOnceWith(`/tasks/${task.id}/scope`,{
 expected_version:task.version,allowed_paths:['src/**','tests/widget.test.ts'],reason:'具体文件'}));
 view.rerender(<Tasks snapshot={{...snapshot,task_scope_issues:{},tasks:[{...task,version:task.version+1,allowed_paths:['src/**','tests/widget.test.ts']}]}} client={client} refresh={()=>undefined}/>);
 expect(screen.getByRole('button',{name:'批准执行'})).toHaveProperty('disabled',false);
 expect(screen.getByText('任务契约：未批准')).toBeTruthy();
 expect(screen.getByText('当前派发：项目调度暂停（不能领取）')).toBeTruthy();
});
it('preserves line positions in both forms',()=>{
 expect(scopeLines('src/**\r\n\r\ntests/widget*.test.ts\r\n')).toEqual(['src/**','','tests/widget*.test.ts']);
});
