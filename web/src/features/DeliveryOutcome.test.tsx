import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { Snapshot } from '../api.generated';
import { ApiClient } from '../api/client';
import { centerSnapshot, centerProject } from '../test/connectionInfo';
import { localRun, localTask, nodeSnapshot } from '../test/nodeSnapshot';
import { artifactTypeLabel, deliveryHold, deliveryLabel, DeliveryFacts, RunDeliveryOutcome, TaskDeliveryOutcome, type DeliveryReport, type OutcomeTask, type OutcomeRun } from './DeliveryOutcome';
import { decisionRecords } from './management';
import { runnerHumanDecision } from './runnerState';

const report: DeliveryReport = { outcome:'partial', process_exit_code:0, process_state:'exited', last_successful_step:'写入文档', remaining_items:['验证链接'], diagnosis:'依赖尚未就绪', continuation_conditions:['原机恢复依赖'] };
const run: OutcomeRun = {...localRun,state:'succeeded',quiescent:true,head:'fixed-head',delivery_outcome:report};
const task: OutcomeTask = {...localTask,hold_reason:'delivery_partial',current_run_id:'',artifact_type:'document',delivery_outcome:{outcome:'partial',source_run_id:run.id,original_node_id:run.node_id,head:run.head,artifact_state:'not_accepted',base:run.base,original_base:run.base,reason:'需要恢复依赖',holding:true,needs_owner_verification:true,report,can_resume:true}};
const snapshot:Snapshot = {...centerSnapshot,tasks:[task],runs:[run],nodes:[nodeSnapshot.node]};

it('does not equate successful process or valid document work with artifact acceptance or business acceptance',()=>{
  const {rerender}=render(<DeliveryFacts task={task} state={task.delivery_outcome!} run={run} host="Windows-dsh"/>);
  const section=screen.getByRole('region',{name:'任务交付结果'});
  expect(within(section).getByText('部分完成')).toBeTruthy();
  expect(within(section).getByText(/报告退出码 0/)).toBeTruthy();
  expect(within(section).getByText('尚未接收固定产物')).toBeTruthy();
  expect(within(section).getByText('尚不能认定需求验收或允许合并')).toBeTruthy();
  expect(within(section).getByText('写入文档')).toBeTruthy();
  expect(within(section).getByText('验证链接')).toBeTruthy();
  expect(within(section).getByText('原机恢复依赖')).toBeTruthy();
  rerender(<DeliveryFacts task={task} state={{...task.delivery_outcome!,outcome:'delivered',artifact_state:'accepted'}} run={run}/>);
  expect(within(section).getByText('中心已接收固定产物（不等于验收）')).toBeTruthy();
  expect(within(section).getByText('尚不能认定需求验收或允许合并')).toBeTruthy();
});

it('uses exact owner-directed version and original source/head; never spends repair allowance or unpauses',async()=>{
  const client=new ApiClient('fixture'); const refresh=vi.fn(); const write=vi.spyOn(client,'write').mockResolvedValue(task);
  const confirm=vi.spyOn(window,'confirm').mockReturnValue(true);
  render(<TaskDeliveryOutcome task={task} snapshot={snapshot} client={client} refresh={refresh}/>);
  const button=screen.getByRole('button',{name:'原机接续交付'}) as HTMLButtonElement;
  expect(button.disabled).toBe(true);
  fireEvent.change(screen.getByLabelText('Owner 接续说明'),{target:{value:'依赖已经恢复'}});
  expect(button.disabled).toBe(false);
  fireEvent.click(button); fireEvent.click(button);
  await waitFor(()=>expect(write).toHaveBeenCalledTimes(1));
  expect(write).toHaveBeenCalledWith(`/tasks/${task.id}/delivery-resume`,{expected_version:task.version,source_run_id:run.id,expected_head:run.head,reason:'依赖已经恢复'});
  await waitFor(()=>expect(button.disabled).toBe(true));
  expect(refresh).toHaveBeenCalledTimes(1);
  confirm.mockRestore();
});

it.each(['paused','stale','missing-stop','revoked','active-run','server-denied','missing-head','remote-unknown'])('disables resume if %s',variant=>{
  const client=new ApiClient('fixture');const write=vi.spyOn(client,'write');
  const current={...task,current_run_id:variant==='active-run'?'active':'',delivery_outcome:{...task.delivery_outcome!,head:variant==='missing-head'?'':run.head,can_resume:variant!=='server-denied'}};
  const s={...snapshot,project:{...centerProject,paused:variant==='paused'},runs:[{...run,quiescent:variant!=='missing-stop'}],nodes:[{...nodeSnapshot.node,revoked:variant==='revoked'}]};
  render(<TaskDeliveryOutcome task={current} snapshot={s} client={client} refresh={vi.fn()} stale={variant==='stale'} remoteUnknown={variant==='remote-unknown'}/>);
  fireEvent.change(screen.getByLabelText('Owner 接续说明'),{target:{value:'已修复'}});
  const button=screen.getByRole('button',{name:'原机接续交付'}) as HTMLButtonElement;
  expect(button.disabled).toBe(true); fireEvent.click(button); expect(write).not.toHaveBeenCalled();
});

it('does not send a technical delivery hold to a generic human decision pool, but keeps genuine scope or budget decisions',()=>{
  expect(runnerHumanDecision(task)).toBe(false);
  expect(decisionRecords(snapshot)).toHaveLength(0);
  const budget={...task,hold_reason:'budget'};
  expect(runnerHumanDecision(budget)).toBe(true);
  expect(decisionRecords({...snapshot,tasks:[budget]})).toHaveLength(1);
});

it('shows explicitly missing evidence in a legacy successful implementation Run without claiming acceptance',()=>{
  render(<RunDeliveryOutcome run={{...run,delivery_outcome:undefined} as OutcomeRun}/>);
  expect(screen.getByText(/旧执行未报告交付结果/)).toBeTruthy();
  expect(screen.queryByText(/中心已接收固定产物/)).toBeNull();
});

it('shows explicit pure documents distinctly from default and unknown types, without inference',()=>{
  expect(artifactTypeLabel({...task,artifact_type:'document'} as OutcomeTask)).toBe('纯文档交付');
  expect(artifactTypeLabel({...localTask,title:'写文档.md'})).toBe('实现（旧任务默认）');
  expect(artifactTypeLabel({...task,artifact_type:'future'} as OutcomeTask)).toMatch(/未识别/);
});


it('keeps normal fixed-candidate review waiting separate from a true delivery hold and permits normal task pause recovery',()=>{
  const normal:OutcomeTask={...task,state:'awaiting_integration',hold_reason:'paused',current_candidate_id:'fixed-candidate',delivery_outcome:{...task.delivery_outcome!,holding:false,outcome:'needs_verification',artifact_state:'accepted',can_resume:false}};
  expect(deliveryHold(normal)).toBe(false);
  expect(deliveryHold({...normal,delivery_outcome:{...normal.delivery_outcome!,holding:true}} as OutcomeTask)).toBe(true);
  const client=new ApiClient('fixture');
  render(<TaskDeliveryOutcome task={normal} snapshot={{...snapshot,tasks:[normal]}} client={client} refresh={vi.fn()}/>);
  expect(screen.getByText('证据待核验')).toBeTruthy();
  expect(screen.queryByRole('button',{name:'原机接续交付'})).toBeNull();
});

it.each([['ready',true,'原机续作已授权 · 等待原主机领取'],['claimed',false,'原机已领取续作 · 核对新执行'],['waiting_stop_evidence',false,'原机续作 · 等待停止和范围回执']] as const)('reports the active original-host continuation state %s without suggesting a duplicate restart', (continuation_state,resume_authorized,label)=>{
  const next:OutcomeTask={...task,hold_reason:'',delivery_outcome:{...task.delivery_outcome!,continuation_state,resume_authorized}};
  expect(deliveryHold(next)).toBe(true);
  expect(deliveryLabel(next)).toBe(label);
  render(<TaskDeliveryOutcome task={next} snapshot={{...snapshot,tasks:[next]}} client={new ApiClient('fixture')} refresh={vi.fn()}/>);
  expect(screen.getByRole('status').textContent).toBe(label);
  expect(screen.queryByRole('button',{name:'原机接续交付'})).toBeNull();
});

it('requires current snapshot verification before authorizing continuation on the new Center', async()=>{
 const current:OutcomeTask={...task,delivery_outcome:{...task.delivery_outcome!,frozen_main:'main-oid'}};
 const client=new ApiClient('fixture');
 const write=vi.spyOn(client,'write').mockResolvedValueOnce({task_version:task.version,source_run_id:run.id,original_node_id:run.node_id,frozen_main:'main-oid',work_input:run.base,head:run.head}).mockResolvedValueOnce(current);
 const refresh=vi.fn();const confirm=vi.spyOn(window,'confirm').mockReturnValue(true);
 render(<TaskDeliveryOutcome task={current} snapshot={snapshot} client={client} refresh={refresh}/>);
 fireEvent.change(screen.getByLabelText('Owner 接续说明'),{target:{value:'恢复依赖'}});
 const button=screen.getByRole('button',{name:'原机接续交付'}) as HTMLButtonElement;
 expect(button.disabled).toBe(true);
 fireEvent.click(screen.getByRole('button',{name:'核验原快照'}));
 await waitFor(()=>expect(button.disabled).toBe(false));
 expect(write).toHaveBeenCalledTimes(1);
 expect(write).toHaveBeenCalledWith(`/tasks/${task.id}/delivery-resume-preview`,{expected_version:task.version,source_run_id:run.id,expected_head:run.head,reason:''});
 expect(screen.getByText('快照核验通过，未授权执行。')).toBeTruthy();
 fireEvent.click(button);
 await waitFor(()=>expect(write).toHaveBeenCalledTimes(2));
 confirm.mockRestore();
});

it('requests only independent fixed snapshot verification from an existing suite',async()=>{
 const current:OutcomeTask={...task,delivery_outcome:{...task.delivery_outcome!,can_resume:false,can_verify:true,artifact_state:'accepted',frozen_main:'main-oid'}};
 const client=new ApiClient('fixture');const write=vi.spyOn(client,'write').mockResolvedValue(current);
 const s={...snapshot,test_suites:[{id:'fixed',version:2,name:'固定快照套件',description:'',stage:'project',enabled:true,categories:[],match_paths:[],platforms:[],requirement_ids:[],checks:[]} ]};
 const confirm=vi.spyOn(window,'confirm').mockReturnValue(true);
 render(<TaskDeliveryOutcome task={current} snapshot={s} client={client} refresh={vi.fn()}/>);
 const verify=screen.getByRole('button',{name:'单独验证固定快照'}) as HTMLButtonElement;
 expect(verify.disabled).toBe(true);
 fireEvent.change(screen.getByLabelText('验证套件'),{target:{value:'fixed'}});
 fireEvent.click(verify);
 await waitFor(()=>expect(write).toHaveBeenCalledOnce());
 expect(write).toHaveBeenCalledWith(`/tasks/${task.id}/delivery-verify`,{expected_version:task.version,source_run_id:run.id,expected_head:run.head,suite_id:'fixed',suite_version:2,budget_seconds:300,max_run_seconds:300});
 confirm.mockRestore();
});
