import { fireEvent,render,screen,waitFor } from '@testing-library/react';
import { expect,it,vi } from 'vitest';
import { ApiClient } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { localRun, localTask } from '../test/nodeSnapshot';
import { TaskScopeEditor } from './TaskScopeEditor';
import { ScopeRequests } from './ScopeRequests';
import type { ScopePreviewResponse, ScopePreviewSnapshot } from './ScopePreview';
import type { ScopeAssessment, Snapshot } from '../api.generated';
const refresh = () => undefined;
const task = {...localTask,state:'ready',allowed_paths:['src/main.ts'],current_run_id:'',current_candidate_id:''};
const complete: ScopePreviewResponse = { complete:true,paths:['src/main.ts','tests/main.test.ts'],added_paths:['tests/main.test.ts'],removed_paths:[],blocked_paths:[],base_commit:'base',
  warnings:[{kind:'test',path:'tests/main.test.ts',detail:'静态测试入口'}],check_matches:[{name:'unit',paths:['tests/main.test.ts'],matched:true}],
  conflicts:[{task_id:'other-task',path:'src/main.ts',detail:'并行修改'}],
};

it('preview is read only; stale results cannot authorize changed paths',async()=>{
 const c=new ApiClient('fixture');
 const query=vi.spyOn(c,'query').mockResolvedValueOnce(complete).mockResolvedValueOnce({...complete,issues:[{line:2,path:'tests/*.ts',message:'不支持文件通配符',suggestions:['tests/main.test.ts']}]});
 const write=vi.spyOn(c,'write').mockResolvedValue({});
 render(<TaskScopeEditor task={task} version={task.version} initialPaths={task.allowed_paths} supported client={c} refresh={refresh} close={refresh}/>);
 const field=screen.getByLabelText(/完整允许路径/);
 fireEvent.change(field,{target:{value:'src/main.ts\ntests/main.test.ts'}});
 fireEvent.click(screen.getByRole('button',{name:'预览范围与影响'}));
 expect(await screen.findByText(/检查命令与路径匹配/)).toBeTruthy();
 expect(screen.getByText(/可能的共享冲突/)).toBeTruthy();
 expect(query).toHaveBeenCalledWith('/task-scope/preview',{task_id:task.id,expected_version:task.version,allowed_paths:['src/main.ts','tests/main.test.ts']});
 expect(write).not.toHaveBeenCalled();
 fireEvent.click(screen.getByLabelText(/我已核对新旧范围差异/));
 fireEvent.change(field,{target:{value:'src/main.ts\ntests/*.ts'}});
 expect((screen.getByRole('button',{name:'批准新范围'}) as HTMLButtonElement).disabled).toBe(true);
 fireEvent.click(screen.getByRole('button',{name:'预览范围与影响'}));
 expect(await screen.findByText(/不支持文件通配符/)).toBeTruthy();
 expect(screen.getByText(/可核对的具体文件候选/)).toBeTruthy();
 fireEvent.change(screen.getByLabelText('变更理由'),{target:{value:'理由'}});
 fireEvent.click(screen.getByRole('button',{name:'批准新范围'}));
 expect(write).not.toHaveBeenCalled();
});

const request: ScopeAssessment & {proposed_paths:string[]}={id:'scope',version:4,run_id:'run',generation:1,task_id:task.id,task_version:task.version,authorization_version:1,goal_version:1,goal_authorization_version:1,automation_version:1,policy_version:1,reason:'增加独立测试文件',paths:['tests/main.test.ts'],state:'awaiting_owner',proposed_paths:['src/main.ts','tests/main.test.ts']};
it('Owner scope decision requires fixed request version and explicit confirmation',async()=>{
 const c=new ApiClient('fixture');
 const write=vi.spyOn(c,'write').mockResolvedValue({});
 vi.spyOn(c,'query').mockResolvedValue(complete);
 const snapshot: Snapshot & ScopePreviewSnapshot={...centerSnapshot,tasks:[task],scope_requests:[request],scope_preview_supported:true};
 render(<ScopeRequests snapshot={snapshot} client={c} refresh={refresh}/>);
 expect((screen.getByRole('button',{name:'批准此范围提议'}) as HTMLButtonElement).disabled).toBe(true);
 fireEvent.click(screen.getByRole('button',{name:'预览范围与影响'}));
 await screen.findByText(/检查命令与路径匹配/);
 fireEvent.click(screen.getByLabelText(/我已核对完整范围/));
 fireEvent.change(screen.getByLabelText('范围审核理由'),{target:{value:'仅此文件'}});
 fireEvent.click(screen.getByRole('button',{name:'批准此范围提议'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/scope-requests/scope/resolve',{expected_version:4,expected_task_version:task.version,action:'approve',reason:'仅此文件'}));
});

it('allows explicit refusal without widening scope',async()=>{
 const c=new ApiClient('fixture');
 const write=vi.spyOn(c,'write').mockResolvedValue({});
 render(<ScopeRequests snapshot={{...centerSnapshot,tasks:[task],scope_requests:[request]}} client={c} refresh={refresh}/>);
 fireEvent.change(screen.getByLabelText('范围审核理由'),{target:{value:'不需要'}});
 fireEvent.click(screen.getByRole('button',{name:'拒绝扩大范围'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/scope-requests/scope/resolve',{expected_version:4,expected_task_version:task.version,action:'deny',reason:'不需要'}));
});

it('allows a version-matching denied scope to be reviewed again only by explicit confirmation',async()=>{
 const c=new ApiClient('fixture');
 const write=vi.spyOn(c,'write').mockResolvedValue({});
 vi.spyOn(c,'query').mockResolvedValue(complete);
 const denied = {...request,state:'denied',resolution:'原拒绝原因',version:5};
 const held = {...task,hold_reason:'scope_denied'};
 const snapshot: Snapshot & ScopePreviewSnapshot={...centerSnapshot,tasks:[held],scope_requests:[denied],scope_preview_supported:true};
 render(<ScopeRequests snapshot={snapshot} client={c} refresh={refresh}/>);
 expect(screen.getByText(/原拒绝原因/)).toBeTruthy();
 expect(screen.queryByRole('button',{name:'拒绝扩大范围'})).toBeNull();
 fireEvent.click(screen.getByRole('button',{name:'预览范围与影响'}));
 await screen.findByText(/检查命令与路径匹配/);
 fireEvent.click(screen.getByLabelText(/我已核对完整范围/));
 fireEvent.change(screen.getByLabelText('范围审核理由'),{target:{value:'已重新核对'}});
 fireEvent.click(screen.getByRole('button',{name:'确认重新批准此范围提议'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/scope-requests/scope/resolve',{expected_version:5,expected_task_version:task.version,action:'approve',reason:'已重新核对'}));
});

it('shows existing preservation evidence and blocks approval of partial preservation',()=>{
 const c=new ApiClient('fixture');
 const partial = {...request,preservation_required:true,preservation:{
  run_id:'run',generation:1,base:'base',state:'partial',manifest_sha256:'hash',omitted_count:1,
  changes:[{path:'tests/main.test.ts',status:'modified',sha256:'hash',size:4}],
  existing_checks:[{name:'prior-check',passed:true,exit_code:0,output:'NOT DISPLAYED',duration_seconds:1}],
 }};
 render(<ScopeRequests snapshot={{...centerSnapshot,tasks:[task],scope_requests:[partial]}} client={c} refresh={refresh}/>);
 expect(screen.getByText(/有 1 项未保全/)).toBeTruthy();
 expect(screen.getByText(/prior-check · 通过/)).toBeTruthy();
 expect(screen.queryByText(/NOT DISPLAYED/)).toBeNull();
 expect((screen.getByRole('button',{name:'批准此范围提议'}) as HTMLButtonElement).disabled).toBe(true);
});

it.each([true,false])('blocked scope is deny only, stopped evidence %s',async(quiescent)=>{
 const c = new ApiClient('fixture'); const write=vi.spyOn(c,'write').mockResolvedValue({});
 const blocked={...request,state:'blocked',task_version:task.version-1,proposed_paths:[]};
 const held={...task,state:'executing',hold_reason:'scope_requested',version:task.version+1,generation:request.generation,
   authorization_version:request.authorization_version,goal_version:request.goal_version,goal_authorization_version:request.goal_authorization_version};
 const run={...localRun,id:request.run_id,task_id:held.id,generation:request.generation,authorization_version:request.authorization_version,state:'stopped',quiescent};
 render(<ScopeRequests snapshot={{...centerSnapshot,tasks:[held],runs:[run],scope_requests:[blocked]}} client={c} refresh={refresh}/>);
 expect(screen.queryByRole('button',{name:'批准此范围提议'})).toBeNull();
 expect(screen.queryByRole('button',{name:'预览范围与影响'})).toBeNull();
 fireEvent.change(screen.getByLabelText('范围审核理由'),{target:{value:'拒绝扩大原权限'}});
 const deny=screen.getByRole('button',{name:'拒绝扩大范围'}) as HTMLButtonElement;
 expect(deny.disabled).toBe(!quiescent);
 fireEvent.click(deny);
 if (quiescent) await waitFor(()=>expect(write).toHaveBeenCalledWith('/scope-requests/scope/resolve',
   {expected_version:request.version,expected_task_version:held.version,action:'deny',reason:'拒绝扩大原权限'}));
 else expect(write).not.toHaveBeenCalled();
});

it('supports reconfirming exact denied scope after stopped evidence',async()=>{
 const c=new ApiClient('fixture'); const write=vi.spyOn(c,'write').mockResolvedValue({});
 const denied={...request,state:'denied',proposed_paths:[]};
 const held={...task,state:'executing',hold_reason:'scope_denied',generation:request.generation,
   authorization_version:request.authorization_version,goal_version:request.goal_version,goal_authorization_version:request.goal_authorization_version};
 const run={...localRun,id:request.run_id,task_id:held.id,generation:request.generation,authorization_version:request.authorization_version,state:'stopped',quiescent:true};
 render(<ScopeRequests snapshot={{...centerSnapshot,tasks:[held],runs:[run],scope_requests:[denied]}} client={c} refresh={refresh}/>);
 fireEvent.change(screen.getByLabelText('范围审核理由'),{target:{value:'保全已核对、仍然拒绝'}});
 fireEvent.click(screen.getByRole('button',{name:'再次确认拒绝扩大范围'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith('/scope-requests/scope/resolve',
   {expected_version:request.version,expected_task_version:held.version,action:'deny',reason:'保全已核对、仍然拒绝'}));
});
