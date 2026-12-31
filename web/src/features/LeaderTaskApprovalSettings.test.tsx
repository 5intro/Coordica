import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ApiClient, ApiError } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { Automation } from './Automation';
import { LeaderTaskApprovalSettings, type TaskApprovalSettings } from './LeaderTaskApprovalSettings';
import { LeaderTaskApprovalEvidence } from './LeaderTaskApprovalEvidence';
import { Audit } from './Audit';
import type { Task, Event } from '../api.generated';

const settings: TaskApprovalSettings = { ...centerSnapshot.automation, enabled: true, auto_approve_tasks: false };
function controls() {
  const client = new ApiClient('fixture');
  const write = vi.spyOn(client, 'write');
  const refresh = vi.fn();
  const confirm = vi.spyOn(window, 'confirm');
  return { client, write, refresh, confirm };
}
const fixtureReceipt = {
  planning_run_id: 'plan-fixture', planning_generation: 1, automation_version: 2,
  task_version: 3, authorization_version: 2, baseline_version: 1, baseline_digest: 'fixture-baseline', policy_version: 1, test_policy_version: 1, policy_digest: 'fixture-policy',
  goal_version: 1, goal_authorization_version: 1, reason: 'fixture-safe', approved_at: '2026-12-31T00:00:00Z',
};
const task = { ...fixtureReceipt, id: 'task-fixture', state: 'ready', approved_version: 3, version: 3 } as unknown as Task;
describe('Owner task approval controls', () => {
  it('does not present old servers as able to grant new permission', () => {
    const { write, client, refresh } = controls();
    const {auto_approve_tasks:_unsupported,...legacy}=centerSnapshot.automation;
    render(<LeaderTaskApprovalSettings settings={legacy as TaskApprovalSettings} client={client} refresh={refresh} stale={false} otherDraftDirty={false} />);
    expect(screen.queryByRole('button', { name: '授权自动批准' })).toBeNull();
    expect(screen.getByText(/未报告此能力/)).toBeTruthy();
    expect(write).not.toHaveBeenCalled();
  });
  it('requires explicit Owner choice and a separate request, waiting for real readback', async () => {
    const { write, confirm, client, refresh } = controls();
    confirm.mockReturnValueOnce(false).mockReturnValueOnce(true);
    write.mockResolvedValue({ ...settings, version: 2, auto_approve_tasks: true });
    const props = { client, refresh, stale: false, otherDraftDirty: false };
    const { rerender } = render(<LeaderTaskApprovalSettings settings={settings} {...props} />);
    fireEvent.click(screen.getByRole('button', { name: '授权自动批准' }));
    expect(write).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: '授权自动批准' }));
    await waitFor(() => expect(write).toHaveBeenCalledExactlyOnceWith('/system/automation/task-approval', { expected_version: 1, enabled: true }));
    await screen.findByText(/权限变更已收到中心回执/);
    expect(screen.getByText(/关闭 · 人工批准/)).toBeTruthy();
    expect((screen.getByRole('button', { name: '授权自动批准' }) as HTMLButtonElement).disabled).toBe(true);
    rerender(<LeaderTaskApprovalSettings settings={{ ...settings, version: 2, auto_approve_tasks: true, enabled: false }} {...props} />);
    expect(screen.getByText(/已授权自动批准/)).toBeTruthy();
    expect(screen.getByText(/当前不会自动批准/)).toBeTruthy();
    write.mockResolvedValue({ ...settings, version: 3, auto_approve_tasks: false });
    fireEvent.click(screen.getByRole('button', { name: '撤销自动批准权限' }));
    await waitFor(() => expect(write).toHaveBeenLastCalledWith('/system/automation/task-approval', { expected_version: 2, enabled: false }));
    confirm.mockRestore();
  });
  it('does not write while stale or a separate system form has unsaved changes', () => {
    const { write, client, refresh } = controls();
    const props = { client, refresh, settings };
    const { rerender } = render(<LeaderTaskApprovalSettings {...props} stale otherDraftDirty={false} />);
    expect((screen.getByRole('button', { name: '授权自动批准' }) as HTMLButtonElement).disabled).toBe(true);
    rerender(<LeaderTaskApprovalSettings {...props} stale={false} otherDraftDirty />);
    fireEvent.click(screen.getByRole('button', { name: '授权自动批准' }));
    expect(write).not.toHaveBeenCalled();
  });
  it('keeps recorded state on denial and invalid readback', async () => {
    const { write, confirm, client, refresh } = controls();
    confirm.mockReturnValue(true);
    write.mockRejectedValueOnce(new ApiError('stale_version', '系统版本已变化', 409)).mockResolvedValue(settings);
    render(<LeaderTaskApprovalSettings settings={settings} client={client} refresh={refresh} stale={false} otherDraftDirty={false} />);
    fireEvent.click(screen.getByRole('button', { name: '授权自动批准' }));
    await screen.findByRole('alert', { name: '' });
    expect(screen.getByText(/系统版本已变化/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '授权自动批准' }));
    await screen.findByText(/未取得可信的权限变更回执/);
    expect(screen.getByText(/关闭 · 人工批准/)).toBeTruthy();
    confirm.mockRestore();
  });
  it('keeps ordinary runtime form independent when enabling automatic operation', async () => {
    const { write, client, refresh } = controls();
    write.mockResolvedValue(settings);
    render(<Automation settings={{ ...settings, enabled: false }} client={client} refresh={refresh} />);
    fireEvent.click(screen.getByLabelText('自动化开关'));
    expect((screen.getByRole('button', { name: '授权自动批准' }) as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(screen.getByRole('button', { name: '保存系统自动化' }));
    await waitFor(() => expect(write).toHaveBeenCalledExactlyOnceWith('/system/automation', { expected_version: 1, settings }));
  });
  it('shows fixed receipts rather than guesses, preserves historical caveat and pending manual state', () => {
    const { rerender } = render(<LeaderTaskApprovalEvidence task={{ ...task, leader_approval: fixtureReceipt }} settings={settings} stale={false} />);
    expect(screen.getByText(/已自动批准此契约版本/)).toBeTruthy();
    rerender(<LeaderTaskApprovalEvidence task={{ ...task, authorization_version: 3, leader_approval: fixtureReceipt }} settings={settings} stale={false} />);
    expect(screen.getByText(/历史批准回执/)).toBeTruthy();
    rerender(<LeaderTaskApprovalEvidence task={{ ...task, state: 'draft' }} settings={{ ...settings, auto_approve_tasks: true }} stale={false} />);
    expect(screen.getByText(/尚未报告该任务的具体未批准原因/)).toBeTruthy();
    expect(screen.getByText(/仍需 Owner 批准/)).toBeTruthy();
  });
  it('localizes the actual audit kind and links to the task, not a fabricated approval', () => {
    const events: Event[] = [{ sequence: 1, time: fixtureReceipt.approved_at, kind: 'task.leader_approved',
      actor: 'leader', object_id: task.id, detail: 'fixture-audit' }];
    render(<Audit events={events} />);
    expect(screen.getByText('Leader 自动批准任务')).toBeTruthy();
    expect(screen.getByRole('link', { name: '核对任务批准回执' }).getAttribute('href')).toBe('#tasks?id=task-fixture');
  });
});
