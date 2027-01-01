import { fireEvent, render, screen, within, waitFor, act } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { Candidate, Snapshot, Task, Run } from '../api.generated';
import { ApiClient } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { localTask, localRun, nodeSnapshot } from '../test/nodeSnapshot';
import { Blocks } from './Blocks';
import { Tasks } from './Tasks';
import { Overview } from './Overview';
import { decisionRecords } from './management';
import { repairResumeAvailable, type RepairDecisionProjection } from './repairDecisionModel';

const candidate: Candidate = {
  id:'fixed',version:3,task_id:localTask.id,source_run_id:localRun.id,authorization_version:2,policy_version:1,
  baseline_version:1,baseline_digest:'fixture',base:'main',head:'implementation-head',main:'main',commit:'abcdef0123456789abcdef0123456789abcdef01',
  state:'rejected',detail:'需要修改',protected:false,approved_commit:'',created_at:'',checks:[],
  review:{candidate:'abcdef0123456789abcdef0123456789abcdef01',run_id:'review',verdict:'changes_requested',summary:'真实代码问题',findings:['unit mismatch']},
};
const task: Task = {...localTask,version:7,authorization_version:2,development_node_id:localRun.node_id,current_run_id:'',
  current_candidate_id:candidate.id,hold_reason:'human_decision',state:'awaiting_integration',generation:3,
  budget_seconds:0,reserved_seconds:0,repairs:0,max_repairs:0};
const production: Run = {...localRun,authorization_version:2,state:'succeeded',quiescent:true,generation:2,head:candidate.head,finished_at:'2026-10-11T05:01:00Z'};
const review: Run = {...localRun,id:'review',node_id:'reviewer',kind:'review',authorization_version:2,state:'succeeded',quiescent:true,generation:3,base:candidate.commit,candidate_id:candidate.id,finished_at:'2026-10-11T05:02:00Z'};
const preserve = {action:'preserve_paused',label:'保持暂停',impact:'不改变原任务',available:true};
const inspect = {action:'inspect_candidate',label:'查看原候选',impact:'核对审查回执',available:true};
const edit = {action:'edit_budget',label:'补充有限返修额度',impact:'只增加已批准额度，需另行恢复',available:true};
const resume = {action:'resume',label:'恢复原机返修',impact:'消耗一次获准返修，仍需验证',available:true};
const base: RepairDecisionProjection = {
  task_id:task.id,task_version:task.version,authorization_version:2,candidate_id:candidate.id,
  candidate_version:candidate.version,candidate_commit:candidate.commit,source_run_id:production.id,review_run_id:review.id,
  source_node_id:production.node_id,target_node_id:production.node_id,reason:'repair_limit_zero',message:'初始上限为零，需要明确批准。',
  repairs_used:0,max_repairs:0,remaining_repairs:0,stop_confirmed:true,authorization_current:true,
  review_verdict:'changes_requested',question:'是否补充一次有限返修？',recommendation:'edit_budget',inbox:true,options:[edit,preserve,inspect],
};
type TestSnapshot = Snapshot & {repair_decisions:Record<string,RepairDecisionProjection>};
const state = (p:RepairDecisionProjection=base,t:Task=task,c:Candidate=candidate,runs:Run[]=[production,review]):TestSnapshot=>({
  ...centerSnapshot,tasks:[t],candidates:[c],runs,nodes:[nodeSnapshot.node],repair_decisions:{[task.id]:p},
});
const client = new ApiClient('fixture');
const refresh = vi.fn();
const navigate = vi.fn();
const renderBlocks = (snapshot:Snapshot,stale=false) => <Blocks snapshot={snapshot} client={client} refresh={refresh} navigate={navigate} snapshotStale={stale}/>;

describe('P1-12: original-node repair decision',()=>{
  it('shows zero-limit facts and scope-preserving choices without copying the entire handoff or task editor',()=>{
    const write=vi.spyOn(client,'write');
    try {
      render(renderBlocks(state()));
      const panel=within(screen.getByRole('region',{name:'原机返修决策'}));
      expect(panel.getByText(/自动返修上限为零/)).toBeTruthy();
      expect(panel.getByText('已用 0 / 上限 0，剩余 0')).toBeTruthy();
      expect(panel.getByText(/审查 Run 结束成功仅代表提交了审查回执/)).toBeTruthy();
      expect(panel.getByText(/授权 v2/)).toBeTruthy();
      expect(panel.queryByRole('button',{name:'恢复原机返修'})).toBeNull();
      expect(screen.queryByRole('region',{name:'固定候选任务交接'})).toBeNull();
      expect(screen.queryByText('更换开发节点')).toBeNull();
      fireEvent.click(panel.getByRole('button',{name:'保持暂停'}));
      expect(panel.getByText(/未提交变更/)).toBeTruthy();
      expect(write).not.toHaveBeenCalled();
      fireEvent.click(panel.getByRole('button',{name:'补充有限返修额度'}));
      expect(panel.getByText(/成功后请刷新并核对当前候选，再明确选择恢复原机返修/)).toBeTruthy();
      expect(panel.getByLabelText('修复轮数上限')).toBeTruthy();
      expect(write).not.toHaveBeenCalled();
      fireEvent.click(panel.getByRole('button',{name:'查看原候选'}));
      expect(navigate).toHaveBeenCalledWith('candidates',candidate.id);
    } finally {write.mockRestore();}
  });
  it('surfaces the actionable question in the overview even without a Leader decision row',()=>{
    const go=vi.fn();
    render(<Overview snapshot={state()} navigate={go}/>);
    const todos=within(screen.getByRole('region',{name:'人工待办'}));
    const button=todos.getByRole('button',{name:/是否补充一次有限返修/});
    expect(button).toBeTruthy();
    fireEvent.click(button);
    expect(go).toHaveBeenCalledWith('blocks','task:'+task.id);
  });
  it('discards the budget form when the fixed candidate changes without implicitly restoring execution',()=>{
    const write=vi.spyOn(client,'write');
    try {
      const view=render(renderBlocks(state()));
      fireEvent.click(screen.getByRole('button',{name:'补充有限返修额度'}));
      expect(screen.getByLabelText('修复轮数上限')).toBeTruthy();
      const updated={...candidate,version:4};
      view.rerender(renderBlocks(state({...base,candidate_version:4},task,updated)));
      expect(screen.queryByLabelText('修复轮数上限')).toBeNull();
      expect(screen.getByText(/预算表单所依据的任务已变化/)).toBeTruthy();
      expect(write).not.toHaveBeenCalled();
    } finally {write.mockRestore();}
  });
  it('requests exactly one version-fenced original-node repair, then prevents duplicate submission until refresh',async()=>{
    let finish!:(value:Task)=>void;
    const write=vi.spyOn(client,'write').mockImplementation(()=> new Promise(resolve=>finish=resolve) as never);
    const confirm=vi.spyOn(window,'confirm').mockReturnValue(true);
    const availableTask={...task,version:8,max_repairs:1};
    const p={...base,task_version:8,max_repairs:1,remaining_repairs:1,reason:'repair_available',
      question:'是否恢复原机返修？',recommendation:'resume',options:[resume,preserve,inspect]};
    try {
      const view=render(renderBlocks(state(p,availableTask)));
      const button=screen.getByRole('button',{name:'恢复原机返修'}) as HTMLButtonElement;
      expect(button.disabled).toBe(false);
      fireEvent.click(button); fireEvent.click(button);
      expect(write).toHaveBeenCalledTimes(1);
      expect(write).toHaveBeenCalledWith('/tasks/task_local/resume',{
        expected_version:8,repair_candidate:{candidate_id:candidate.id,candidate_version:3,candidate_commit:candidate.commit,
          authorization_version:2,review_run_id:review.id,target_node_id:production.node_id},
      });
      await act(async()=>finish({...availableTask,repairs:1,state:'ready'}));
      await waitFor(()=>expect(button.disabled).toBe(true));
      fireEvent.click(button); expect(write).toHaveBeenCalledTimes(1);
      const exhausted={...availableTask,version:9,repairs:1};
      view.rerender(renderBlocks(state({...p,task_version:9,repairs_used:1,remaining_repairs:0,reason:'repair_budget_exhausted',options:[edit,preserve]},exhausted)));
      expect(screen.queryByRole('button',{name:'恢复原机返修'})).toBeNull();
      expect(screen.getByText('已用 1 / 上限 1，剩余 0')).toBeTruthy();
    } finally {write.mockRestore();confirm.mockRestore();}
  });
  it('disables an action when the candidate, authorization, stop evidence or snapshot has changed',()=>{
    const t={...task,version:8,max_repairs:1};
    const p={...base,task_version:8,max_repairs:1,remaining_repairs:1,reason:'repair_available',options:[resume,preserve]};
    expect(repairResumeAvailable(state(p,t),t,p)).toBe(true);
    expect(repairResumeAvailable(state(p,t,{...candidate,version:4}),t,p)).toBe(false);
    expect(repairResumeAvailable(state(p,{...t,authorization_version:3}),{...t,authorization_version:3},p)).toBe(false);
    expect(repairResumeAvailable(state(p,t,candidate,[production,{...review,quiescent:false}]),t,p)).toBe(false);
    expect(repairResumeAvailable(state(p,t,candidate,[production]),t,p)).toBe(false);
    const view=render(renderBlocks(state(p,t),true));
    expect((screen.getByRole('button',{name:'恢复原机返修'}) as HTMLButtonElement).disabled).toBe(true);
    view.rerender(renderBlocks(state(p,t,{...candidate,version:4})));
    expect((screen.getByRole('button',{name:'恢复原机返修'}) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText(/当前快照已过期，或候选、授权、预算版本已变化/)).toBeTruthy();
  });
  it('routes evidence-only blocks to the original fixed candidate, not a code repair, and leaves automated diagnosis outside the inbox',()=>{
    const missing={...candidate,review:{...candidate.review!,verdict:'blocked',findings:[],recovery:{category:'evidence_missing',reason:'回执缺失'}}};
    const p={...base,reason:'evidence_missing',question:'是否核对缺失证据？',review_verdict:'blocked',recommendation:'inspect_candidate',options:[inspect,preserve]};
    const write=vi.spyOn(client,'write');
    try {
      const view=render(renderBlocks(state(p,task,missing)));
      expect(screen.getByText(/外部审查证据不足/)).toBeTruthy();
      expect(screen.queryByRole('button',{name:'补充有限返修额度'})).toBeNull();
      expect(screen.queryByRole('button',{name:'恢复原机返修'})).toBeNull();
      fireEvent.click(screen.getByRole('button',{name:'查看原候选'}));
      expect(navigate).toHaveBeenCalledWith('candidates',candidate.id);
      expect(write).not.toHaveBeenCalled();
      view.unmount();
      render(<Tasks snapshot={state(p,task,missing)} client={client} refresh={refresh}/>);
      expect((screen.getByRole('button',{name:'恢复原机返修'}) as HTMLButtonElement).disabled).toBe(true);
      expect(screen.getByRole('link',{name:'查看原机返修决策 →'}).getAttribute('href')).toContain('#blocks?id=');
      const waitingTask={...task,hold_reason:'failure_assessment'};
      expect(decisionRecords(state({...p,reason:'failure_diagnosis',inbox:false},waitingTask,missing))).toHaveLength(0);
    } finally {write.mockRestore();}
  });
});
