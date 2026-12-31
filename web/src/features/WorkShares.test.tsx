import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { Snapshot } from '../api.generated';
import { ApiClient } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { localTask, nodeSnapshot } from '../test/nodeSnapshot';
import { WorkShares, TaskWorkShare, type WorkShare, type ShareSnapshot } from './WorkShares';
import { TaskForm } from './TaskForm';
import { Tasks } from './Tasks';

const nodeA = { ...nodeSnapshot.node, name: '开发主机', id: 'node-a' };
const nodeB = { ...nodeSnapshot.node, name: '开发主机', id: 'node-b' };
const share: WorkShare = {
  id: 'share-a', title: '物理模块', version: 4, node_id: 'node-a', proposed_node_id: 'node-b',
  confirmed: false, created_at: '', updated_at: '',
};
const snapshot = { ...centerSnapshot, nodes: [nodeA, nodeB], work_shares: [share] };
const noop = () => undefined;

describe('work share owner decisions', () => {
  it('distinguishes same-name nodes and submits explicit versioned confirmation', async () => {
    const client = new ApiClient('fixture');
    const write = vi.spyOn(client, 'write').mockResolvedValue({});
    render(<WorkShares snapshot={snapshot} client={client} refresh={noop} />);
    const selector = screen.getByLabelText('确认或调整主责节点') as HTMLSelectElement;
    expect(selector.value).toBe('node-b');
    expect(within(selector).getByRole('option', { name: /node-a/ })).toBeTruthy();
    expect(within(selector).getByRole('option', { name: /node-b/ })).toBeTruthy();
    fireEvent.change(screen.getByLabelText('绑定或转派原因'), { target: { value: '调整分工' } });
    fireEvent.click(screen.getByRole('button', { name: '确认 Leader 提议或调整' }));
    await waitFor(() => expect(write).toHaveBeenCalledWith('/work-shares/share-a/bind', {
      expected_version: 4, node_id: 'node-b', reason: '调整分工',
    }));
  });

  it('retains unbound shares when there are fewer nodes and does not automatically write', () => {
    const client = new ApiClient('fixture');
    const write = vi.spyOn(client, 'write');
    render(<WorkShares snapshot={{ ...snapshot, nodes: [], work_shares: [{ ...share, node_id: undefined, proposed_node_id: undefined }] }} client={client} refresh={noop} />);
    expect(screen.getByText(/工作份额多于未撤销节点/)).toBeTruthy();
    expect(screen.getByText(/当前主责：未绑定/)).toBeTruthy();
    expect(write).not.toHaveBeenCalled();
  });

  it('does not submit changes while a member has execution evidence', () => {
    const task = { ...localTask, work_share_id: share.id, current_run_id: 'run-active' };
    render(<WorkShares snapshot={{ ...snapshot, tasks: [task] }} client={new ApiClient('fixture')} refresh={noop} />);
    fireEvent.change(screen.getByLabelText('绑定或转派原因'), { target: { value: '调整分工' } });
    expect((screen.getByRole('button', { name: '确认 Leader 提议或调整' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('shows server waiting reason and keeps task move explicit', () => {
    const task = { ...localTask, work_share_id: share.id, assigned_node_id: 'node-a', dispatch_wait_reason: 'offline_node' };
    render(<TaskWorkShare task={task} snapshot={snapshot} client={new ApiClient('fixture')} refresh={noop} />);
    expect(screen.getByText(/等待主责节点上线；不会自动改派/)).toBeTruthy();
    expect(screen.getByText(/主责节点：开发主机.*node-a/)).toBeTruthy();
    expect((screen.getByRole('button', { name: '确认任务归属' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('exposes the first share entry even before any shares exist', async () => {
    const client = new ApiClient('fixture');
    const write = vi.spyOn(client, 'write').mockResolvedValue({});
    window.location.hash = '#tasks';
    const first: Snapshot & ShareSnapshot = { ...snapshot, work_shares: undefined, work_share_routing: true };
    render(<Tasks snapshot={first} client={client} refresh={noop} />);
    fireEvent.click(screen.getByRole('button', { name: '工作份额' }));
    fireEvent.change(await screen.findByLabelText('新增份额名称'), { target: { value: '底层模块' } });
    fireEvent.click(screen.getByRole('button', { name: '建立工作份额' }));
    await waitFor(() => expect(write).toHaveBeenCalledWith('/work-shares', { title: '底层模块' }));
    window.location.hash = '';
  });

  it('prevents editing stale share snapshot and retains explicit user choice', () => {
    const client = new ApiClient('fixture');
    const write = vi.spyOn(client, 'write');
    render(<WorkShares snapshot={snapshot} client={client} refresh={noop} snapshotStale />);
    fireEvent.change(screen.getByLabelText('绑定或转派原因'), { target: { value: '调整分工' } });
    expect((screen.getByRole('button', { name: '确认 Leader 提议或调整' }) as HTMLButtonElement).disabled).toBe(true);
    expect(write).not.toHaveBeenCalled();
  });

  it('uses parent share by default when creating a child draft', async () => {
    const client = new ApiClient('fixture');
    const write = vi.spyOn(client, 'write').mockResolvedValue({ id: 'task-new' });
    const parent = { ...localTask, work_share_id: share.id };
    const { container } = render(<TaskForm snapshot={snapshot} client={client} refresh={noop} onCreated={noop} onCancel={noop}
      requirements={[]} tasks={[parent]} nodes={[nodeA, nodeB]} />);
    fireEvent.change(screen.getByLabelText('任务标题'), { target: { value: '新任务' } });
    fireEvent.change(screen.getByLabelText('目标与非目标'), { target: { value: '目标' } });
    fireEvent.change(screen.getByLabelText('可观察验收条件'), { target: { value: '通过' } });
    fireEvent.change(container.querySelector('[name="paths"]')!, { target: { value: 'src/**' } });
    fireEvent.change(container.querySelector('[name="tool"]')!, { target: { value: 'codex' } });
    fireEvent.change(screen.getByLabelText(/^父任务/), { target: { value: parent.id } });
    const select = screen.getByLabelText(/^工作份额/) as HTMLSelectElement;
    expect(select.disabled).toBe(true);
    expect(select.value).toBe(share.id);
    fireEvent.click(screen.getByRole('button', { name: '保存草稿' }));
    await waitFor(() => expect(write).toHaveBeenCalledWith('/tasks', expect.objectContaining({
      work_share_id: share.id, parent_task_id: parent.id,
    })));
  });
});
