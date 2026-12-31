import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { expect,it,vi } from 'vitest';
import { ApiClient } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { nodeSnapshot, localTask, localRun } from '../test/nodeSnapshot';
import { Agents } from './Agents';
import { Tasks } from './Tasks';

const c = new ApiClient('fixture');
const refresh = () => undefined;
const navigate = vi.fn();
const reported={...nodeSnapshot.node,platform:'windows-amd64',last_seen:new Date().toISOString(),
  execution_preflight_version:1,execution_preflights:[{tool:'codex',role:'implement',ready:true,code:'ready'},
  {tool:'codex',role:'review',ready:false,code:'windows_sandbox_readonly_violation'}]};

it('shows Center selected node preflight and hides ready for old or offline evidence',()=>{
 window.location.hash='#agents';
 const initial={...centerSnapshot,nodes:[reported]};
 const view=render(<Agents snapshot={initial} client={c} refresh={refresh} navigate={navigate}/>);
 expect(screen.getByText('实际隔离预检')).toBeTruthy();
 expect(screen.getByText(/最近一次预检通过/)).toBeTruthy();
 expect(screen.getByText(/只读隔离校验失败/)).toBeTruthy();
 view.rerender(<Agents snapshot={{...initial,nodes:[{...reported,last_seen:new Date(Date.now()-31000).toISOString()}]}} client={c} refresh={refresh} navigate={navigate}/>);
 expect(screen.queryByText(/最近一次预检通过/)).toBeNull();
 expect(screen.getByText(/当前未核实/)).toBeTruthy();
 view.rerender(<Agents snapshot={{...initial,nodes:[{...reported,execution_preflights:[],execution_preflight_version:0}]}} client={c} refresh={refresh} navigate={navigate}/>);
 expect(screen.getByText(/版本探测成功不代表可以执行/)).toBeTruthy();
 window.location.hash='';
});

it('shows task preflight failure remediation and Owner recovery action',async()=>{
 window.location.hash='#tasks';
 const write=vi.spyOn(c,'write').mockResolvedValue({});
 const task={...localTask,state:'ready',hold_reason:'execution_preflight_failed',current_run_id:'',current_candidate_id:''};
 render(<Tasks snapshot={{...centerSnapshot,tasks:[task]}} client={c} refresh={refresh}/>);
 expect(screen.getByText(/请在 Agent 管理核对主责节点实际预检/)).toBeTruthy();
 fireEvent.click(screen.getByRole('button',{name:'恢复'}));
 await waitFor(()=>expect(write).toHaveBeenCalledWith(`/tasks/${task.id}/resume`,{expected_version:task.version}));
 window.location.hash='';
});

it('explains a zero-exit command denial and links to the precise failed generation', () => {
  window.location.hash = '#tasks';
  const task = { ...localTask, tool: 'codex', hold_reason: 'human_decision', current_run_id: '' };
  const failed = { ...localRun, tool: 'codex', state: 'failed', failure_kind: 'command_denied', quiescent: true };
  const previous = { ...failed, id: 'older', generation: failed.generation - 1, failure_kind: 'environment_unready' };
  render(<Tasks snapshot={{ ...centerSnapshot, tasks: [task], runs: [previous, failed] }} client={c} refresh={refresh}/>);
  expect(screen.getByText(/命令审批或隔离权限被拒/)).toBeTruthy();
  expect(screen.queryByText('执行中')).toBeNull();
  expect(screen.getAllByText('失败').length).toBeGreaterThan(0);
  expect(screen.getByRole('link', { name: '查看原执行' }).getAttribute('href')).toBe('#runs?id=' + failed.id);
  window.location.hash = '';
});
