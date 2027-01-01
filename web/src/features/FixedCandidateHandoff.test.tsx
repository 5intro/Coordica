import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { it, expect, vi } from 'vitest';
import type {Snapshot,Task} from '../api.generated';
import {ApiClient} from '../api/client';
import {FixedCandidateHandoff} from './FixedCandidateHandoff';

const task={id:'task-1',version:9,authorization_version:4,state:'ready',hold_reason:'human_decision',reserved_seconds:0,current_run_id:'',current_candidate_id:'',repairs:1,max_repairs:1} as Task;
const original={id:'old',task_id:task.id,authorization_version:4,commit:'aaaabbbbcccc',main:'111122223333',confirmed_main:'222233334444',at:'2027-01-01T00:00:00Z',from_node_id:'a',to_node_id:'b',reason:'original'};
const current={...original,id:'new',supersedes_id:'old',confirmed_main:'333344445555'};
const snapshot={fixed_candidate_handoffs:[original,current],runs:[],candidates:[],nodes:[]} as unknown as Snapshot;
it('explicitly reconfirms latest handoff and does not request new scope or repair allowance',async()=>{
 const client=new ApiClient('owner'), refresh=vi.fn();
 const query=vi.spyOn(client,'query').mockResolvedValue({task_version:task.version,commit:current.commit,current_main:'555566667777'});
 const write=vi.spyOn(client,'write').mockResolvedValue(task);
 render(<FixedCandidateHandoff task={task} snapshot={snapshot} client={client} refresh={refresh}/>);
 fireEvent.click(screen.getByRole('button',{name:'重新核对交接主干'}));
 const textarea=await screen.findByLabelText('重新确认原因');
 expect(query).toHaveBeenCalledWith('/tasks/task-1/fixed-handoff-reconfirm-preview',{expected_version:9,handoff_id:'new'});
 fireEvent.change(textarea,{target:{value:'主干再次变化'}});
 expect((screen.getByRole('button',{name:'保存本次确认，不增加额度'}) as HTMLButtonElement).disabled).toBe(true);
 fireEvent.click(screen.getByText('明确确认当前主干，仍使用原固定代码'));
 fireEvent.click(screen.getByRole('button',{name:'保存本次确认，不增加额度'}));
 await waitFor(()=>expect(refresh).toHaveBeenCalled());
 expect(write).toHaveBeenCalledWith('/tasks/task-1/fixed-handoff-reconfirm',{expected_version:9,handoff_id:'new',expected_current_main:'555566667777',reason:'主干再次变化'});
});
