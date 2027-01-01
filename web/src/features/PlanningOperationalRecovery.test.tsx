import { fireEvent, render, screen, within, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { PlanningRun, Decision } from '../api.generated';
import { ApiClient } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { Planning, emptyGoal } from './Planning';
import { Blocks } from './Blocks';
import { LeaderQuestions } from './leader/LeaderQuestions';

const run: PlanningRun = {
  id:'plan-recovery', version:9, baseline_version:1, baseline_digest:'fixture', scope_request_id:'',
  document_version:7, authorization_version:3, automation_version:1, generation:1,
  state:'unknown_live', attempt:1, max_retries:2, grant_seconds:30, elapsed_seconds:12,
  lease_until:'', deadline:'', started_at:'', tree_stopped:false, settled:true, session_id:'',
  detail:'process tree stop could not be proven', task_ids:[], execution_adapter:'codex_cli',
  process_id:123, working_directory:'/work', task_mapping:[],
};
const decision: Decision = {
  id:'d-stop', version:4, source_kind:'planning_run', source_id:run.id, source_version:run.version,
  document_version:7, authorization_version:3, kind:'unknown_live', evidence:run.detail,
  actions:['confirm_stopped'], status:'open', resolution:'',
};
const snapshot = {...centerSnapshot, planning_document:{...emptyGoal, version:7, authorization_version:3},
  planning_runs:[{...run,id:'other'},run], decisions:[decision]};

it('moves exact planning stop confirmation to its source, preserving old deep links and the decision/source version fences', async () => {
  const client = new ApiClient('owner');
  const write = vi.spyOn(client,'write').mockResolvedValue({});
  const refresh=vi.fn(), navigate=vi.fn();
  const inbox=render(<Blocks snapshot={snapshot} client={client} refresh={refresh} navigate={navigate}/>);
  expect(within(screen.getByRole('region',{name:'阻断列表'})).queryByText(/运行状态未知/)).toBeNull();
  inbox.unmount();
  window.history.replaceState(null, '', '/#blocks?id=decision%3Ad-stop');
  try {
    const legacy=render(<Blocks snapshot={snapshot} client={client} refresh={refresh} navigate={navigate}/>);
    fireEvent.click(screen.getByRole('button',{name:'来源 v9 →'}));
    expect(navigate).toHaveBeenCalledExactlyOnceWith('planning',run.id);
    expect(write).not.toHaveBeenCalled();
    legacy.unmount();
  } finally { window.history.replaceState(null, '', '/'); }
  const questions=render(<LeaderQuestions snapshot={snapshot} client={client} refresh={refresh}/>);
  expect(screen.getByRole('link',{name:'核对原执行 →'}).getAttribute('href')).toBe('#planning?id=plan-recovery');
  questions.unmount();
  const view=render(<Planning snapshot={snapshot} client={client} refresh={refresh} initialId={run.id}/>);
  const source=screen.getByRole('region',{name:'规划运行恢复操作'});
  expect(source.closest('article')?.className).toBe('selected-record');
  fireEvent.change(within(source).getByLabelText('决策操作'),{target:{value:'confirm_stopped'}});
  fireEvent.click(within(source).getByRole('button',{name:'提交决策处理'}));
  expect(write).not.toHaveBeenCalled();
  fireEvent.change(within(source).getByLabelText('决策证据'),{target:{value:'Verified fixture PID 123 and tree stopped'}});
  const newer={...snapshot,planning_runs:[{...run,version:10}],decisions:[{...decision,version:5,source_version:10}]};
  view.rerender(<Planning snapshot={newer} client={client} refresh={refresh} initialId={run.id}/>);
  fireEvent.click(screen.getByRole('button',{name:'提交决策处理'}));
  expect(write).not.toHaveBeenCalled();
  expect(screen.getByRole('alert').textContent).toContain('来源版本已变化');
  fireEvent.click(screen.getByRole('button',{name:'载入当前决策'}));
  fireEvent.change(screen.getByLabelText('决策操作'),{target:{value:'confirm_stopped'}});
  fireEvent.change(screen.getByLabelText('决策证据'),{target:{value:'Verified fixture PID 123 and tree stopped'}});
  fireEvent.click(screen.getByRole('button',{name:'提交决策处理'}));
  await waitFor(()=>expect(write).toHaveBeenCalledExactlyOnceWith('/decisions/d-stop/resolve',{
      expected_version:5,expected_source_version:10,action:'confirm_stopped',evidence:'Verified fixture PID 123 and tree stopped',
  }));
  expect(screen.getByText(/进程树未确认停止/)).toBeTruthy();
  view.rerender(<Planning snapshot={{...newer,planning_runs:[{...run,version:11,state:'stopped',tree_stopped:true}],decisions:[{...decision,version:6,status:'resolved'}]}} client={client} refresh={refresh}/>);
  expect(screen.queryByRole('region',{name:'规划运行恢复操作'})).toBeNull();
});

it('keeps expired or invalid planning results recoverable on the original run without putting them in the decision pool',()=>{
  const client=new ApiClient('owner'), refresh=vi.fn();
  render(<Planning snapshot={{...snapshot,decisions:[{...decision,id:'invalid',kind:'invalid_plan',actions:['dismiss','edit_goal','evaluate']}]}} client={client} refresh={refresh}/>);
  const source=screen.getByRole('region',{name:'规划运行恢复操作'});
  expect(within(source).getByRole('option',{name:'evaluate'})).toBeTruthy();
});

it('keeps stale unstarted continuous planning distinct from a confirmed stopped and settled record without spawning work',()=>{
  const client=new ApiClient('owner'), refresh=vi.fn(); const write=vi.spyOn(client,'write');
  const stale:PlanningRun={...run,purpose:'continuous_planning',state:'stale',tree_stopped:false,settled:false,process_id:0,elapsed_seconds:0,task_ids:[],detail:'规划授权已变化，未启动 Leader'};
  const base={...snapshot,planning_runs:[stale],decisions:[],tasks:[]};
  const view=render(<Planning snapshot={base} client={client} refresh={refresh} initialId={stale.id}/>);
  const selected=()=>within(screen.getByText(stale.id).closest('article')!);
  expect(selected().getByText(/进程树未确认停止 · 未结算/)).toBeTruthy();
  expect(selected().queryByText(/中心记录进程树已停止/)).toBeNull();
  view.rerender(<Planning snapshot={{...base,planning_runs:[{...stale,version:stale.version+1,tree_stopped:true,settled:true}]}} client={client} refresh={refresh} initialId={stale.id}/>);
  expect(selected().getByText(/中心记录进程树已停止 · 已结算/)).toBeTruthy();
  expect(selected().getByText('任务映射：尚未记录')).toBeTruthy();
  expect(selected().queryByText(/未确认停止/)).toBeNull();
  expect(screen.queryByRole('region',{name:'规划运行恢复操作'})).toBeNull();
  expect(write).not.toHaveBeenCalled();
});
