import {render,screen,within} from '@testing-library/react';
import {describe,expect,it} from 'vitest';
import {nodeSnapshot} from '../test/nodeSnapshot';
import {FormalExecutionHistory} from './FormalExecutionHistory';
import {RunnerPreflightStatus} from './RunnerPreflightStatus';
import type {Node} from '../api.generated';
const when='2027-01-02T03:00:00Z';
const task={source:'task',stage:'formal_command',evidence_source:'command_event',code:'windows_command_not_started',observed_at:when,run_id:'run_original',command_verified:false,internal_exit:-1,process_exit:0,tree_stopped:true,approval_observation:'not_reported',ready:false};
const diag={source:'diagnostic',stage:'formal_verification',evidence_source:'formal_probe',code:'formal_command_unverified',observed_at:'2027-01-02T03:03:00Z',command_verified:false,process_exit:0,tree_stopped:true,approval_observation:'matches',ready:false};
const other={...task,stage:'cli_launch',evidence_source:'process_start',code:'windows_helper_timeout',run_id:'run_review',internal_exit:undefined,process_exit:undefined};
const node=(history?:unknown)=>(history===undefined?nodeSnapshot.node:{...nodeSnapshot.node,formal_history:history}) as Node;
const section=()=>screen.getByRole('region',{name:'正式执行历史（按角色）'});

describe('persisted formal execution history',()=>{
 it('renders original business failure and later diagnostic separately per role, with exact exit distinctions',()=>{
  render(<FormalExecutionHistory node={node([{role:'implement',last_task_failure:task,last_diagnostic:diag},{role:'review',last_task_failure:other}])} stale={false}/>);
  const scope=within(section());expect(scope.getAllByText(/原业务任务故障/)).toHaveLength(2);
  expect(scope.getByText(/内部命令未取得执行成功证据（windows_command_not_started）/)).toBeTruthy();
  expect(scope.getByText(/无真实命令回读证据（formal_command_unverified）/)).toBeTruthy();
  expect(scope.getByText(/Windows 辅助程序启动超时（windows_helper_timeout）/)).toBeTruthy();
  expect(scope.getByText(/内部命令退出码：-1 · 外层进程退出码：0/)).toBeTruthy();
  expect(scope.getByText(/内部命令退出码：未报告 · 外层进程退出码：未报告/)).toBeTruthy();
  expect(scope.getByText('run_original')).toBeTruthy();expect(scope.getByText('run_review')).toBeTruthy();
 });
 it('keeps original failure after later successful diagnostic and labels stale history as non-current',()=>{
  const v=render(<RunnerPreflightStatus node={node([{role:'implement',last_task_failure:task,last_diagnostic:diag}])} stale={false}/>);
  expect(screen.getByText('run_original')).toBeTruthy();
  v.rerender(<RunnerPreflightStatus node={node([{role:'implement',last_task_failure:task,last_diagnostic:{...diag,code:'ready',ready:true,command_verified:true,recovery_run_id:'run_original'}}])} stale/>);
  expect(screen.getAllByText('run_original')).toHaveLength(2);expect(screen.getByText(/上次成功取得的历史报告，当前节点状态未核实/)).toBeTruthy();
  expect(screen.getByText(/该次历史诊断已核验，不代表当前任务成功/)).toBeTruthy();expect(screen.getByText(/内部命令未取得执行成功证据/)).toBeTruthy();
 });
 it('treats absent legacy and unrecognized values conservatively without exposing raw details',()=>{
  const v=render(<FormalExecutionHistory node={node()} stale={false}/>);expect(screen.getByText(/旧版或未上报/)).toBeTruthy();expect(screen.getAllByText('尚未报告此类历史。')).toHaveLength(4);
  v.rerender(<FormalExecutionHistory node={node([{role:'implement',last_task_failure:{...task,code:'secret-token',stage:'secret-path',evidence_source:'secret-env',internal_exit:'secret-exit',run_id:'secret-credential',observed_at:'secret-date'}}])} stale={false}/>);
  expect(screen.queryByText(/secret-/)).toBeNull();expect(screen.getByText(/故障原因：未知或未报告/)).toBeTruthy();expect(screen.getByText(/内部命令退出码：未报告 · 外层进程退出码：0/)).toBeTruthy();
 });
 it('does not interpret duplicate role or wrong source records',()=>{
  const v=render(<FormalExecutionHistory node={node([{role:'implement',last_task_failure:task},{role:'implement',last_task_failure:other},{role:'review',last_diagnostic:task}])} stale={false}/>);
  expect(screen.getByText('重复角色记录，历史无法核对。')).toBeTruthy();expect(screen.getByText('记录来源无法核对，不展示该条历史。')).toBeTruthy();expect(screen.queryByText('run_original')).toBeNull();
  v.rerender(<FormalExecutionHistory node={node([{role:'review',last_diagnostic:{...diag,code:'ready',ready:true,tree_stopped:false}}])} stale={false}/>);expect(screen.getByText(/记录状态不一致，不能作为成功证据/)).toBeTruthy();expect(screen.queryByText(/该次历史诊断已核验/)).toBeNull();
  v.rerender(<FormalExecutionHistory node={{...node(),platform:'linux/amd64'}} stale={false}/>);expect(screen.queryByRole('region',{name:'正式执行历史（按角色）'})).toBeNull();
 });
});
