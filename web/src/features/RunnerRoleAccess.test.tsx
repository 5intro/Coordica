import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { LocalClient } from '../api/localClient';
import { runnerAllows } from '../api/workspaceAccess';
import { nodeSnapshot, localRun } from '../test/nodeSnapshot';
import { RunnerPool } from './RunnerPool';
import { RunnerPools } from './RunnerPools';
import { RunnerSubmissions } from './RunnerSubmissions';

describe('Runner shared role and records', () => {
  const readOnly = { ...nodeSnapshot, workspace_access: { role: 'node', project_id: 'project_fixture',
    node_id: nodeSnapshot.node.id, capabilities: ['read_own_runs', 'read_assigned_tasks'] } };

  it('keeps legacy scoped reads but never grants owner actions or absent explicit submission permission', () => {
    expect(runnerAllows(nodeSnapshot, 'read_own_runs')).toBe(true);
    expect(runnerAllows(readOnly, 'submit_requirement')).toBe(false);
    expect(runnerAllows({ ...readOnly, workspace_access: { ...readOnly.workspace_access, role: 'owner' } }, 'read_own_runs')).toBe(false);
    const client = new LocalClient();
    const send = vi.spyOn(client, 'submitRequirement');
    render(<RunnerSubmissions visible snapshot={readOnly} stale={false} related="" setRelated={vi.fn()} client={client}
      refresh={vi.fn()} onReceipt={vi.fn()} receipt={null} />);
    const submit = screen.getByRole('button', { name: '提交到中心' });
    expect((submit as HTMLButtonElement).disabled).toBe(true);
    fireEvent.submit(submit.closest('form')!);
    expect(send).not.toHaveBeenCalled();
    expect(screen.getByText('本机没有提交需求权限，请联系 Owner 核对。')).toBeTruthy();
  });

  it('does not render a receipt page without its explicit read capability', () => {
    render(<RunnerPools snapshot={readOnly} stale={false} page="candidates" navigate={vi.fn()} />);
    expect(screen.getByText('当前节点没有此页面的读取权限')).toBeTruthy();
  });

  it('historical tasks remain associated with original local Run, never current task private body', () => {
    const task = nodeSnapshot.tasks![0];
    const history = { ...readOnly, assigned_task_ids: [], historical_task_ids: [task.id],
      runs: [{ ...localRun, task_id: task.id, state: 'failed' }],
      tasks: [{ ...task, description: 'unexpected private current description', current_run_id: localRun.id, title: '历史执行关联任务', state: 'failed' }] };
    render(<RunnerPools snapshot={history} stale={false} page="tasks" navigate={vi.fn()} />);
    expect(screen.getByText(/此任务已离开本机当前授权范围/)).toBeTruthy();
    expect(screen.queryByText('unexpected private current description')).toBeNull();
    expect(screen.queryByRole('button', { name: '关联此任务提需求' })).toBeNull();
    expect(screen.getByRole('button', { name: /查看本任务执行记录/ })).toBeTruthy();
  });

  it('shared list follows exact focus and never transfers removed selection to neighbor', () => {
    const items = [{id:'a',title:'A record',meta:'fixture',detail:<p>detail A</p>},
      {id:'b',title:'B record',meta:'fixture',detail:<p>detail B</p>}];
    const { rerender } = render(<RunnerPool items={items} focus="a" note="note" empty="empty" />);
    expect(screen.getByText('detail A')).toBeTruthy();
    rerender(<RunnerPool items={items} focus="b" note="note" empty="empty" />);
    expect(screen.getByText('detail B')).toBeTruthy();
    rerender(<RunnerPool items={[items[0]]} focus="b" note="note" empty="empty" />);
    expect(screen.getByText('所选记录已不可用，请重新选择')).toBeTruthy();
    expect(screen.queryByText('detail A')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /A record/ }));
    expect(screen.getByText('detail A')).toBeTruthy();
  });
});

it('shows only fixed claimed demand versions in the requirement pool, not stand-alone proposals or unclaimed tasks', () => {
  const task = nodeSnapshot.tasks![0];
  const run = { ...localRun, requirement_revisions: { fixed: 1 } };
  const claim = { run_id:run.id,task_id:run.task_id,requirement_id:'fixed',content_revision:1,
    state:'active',title:'实际领取版本',body:'固定授权正文' };
  const snapshot = { ...nodeSnapshot,
    runs:[run],tasks:[task,{...task,id:'unclaimed',title:'未领取私密任务'}],
    assigned_task_ids:[task.id,'unclaimed'],
    requirements:[{id:'own',title:'普通自行提交',body:'只在提交区',version:1,source_node_id:nodeSnapshot.node.id,created_at:run.started_at}],
    workbench:{reviews:[],documents:[],tests:[],claimed_requirements:[claim]},
  };
  const navigate = vi.fn();
  const view = render(<RunnerPools snapshot={snapshot} stale={false} page="requirements" navigate={navigate} />);
  expect(screen.getByText('固定授权正文')).toBeTruthy();
  expect(screen.queryByText('普通自行提交')).toBeNull();
  view.rerender(<RunnerPools snapshot={snapshot} stale={false} page="tasks" navigate={navigate} />);
  expect(screen.queryByText('未领取私密任务')).toBeNull();
});
