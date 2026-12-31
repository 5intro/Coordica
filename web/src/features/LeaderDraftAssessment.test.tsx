import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { PlanningRun, Snapshot, Task } from '../api.generated';
import { ApiClient } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { readyInitialization } from '../test/initialization';
import { localTask } from '../test/nodeSnapshot';
import { emptyGoal } from './Planning';
import { LeaderDraftAssessment } from './LeaderDraftAssessment';
import { Tasks } from './Tasks';

const draft: Task = { ...localTask, state: 'draft', baseline_version: 0, baseline_digest: '', approved_version: 0,
  generation: 0, reserved_seconds: 0, current_run_id: '', requirement_ids: ['req'] };
const initialized = { ...readyInitialization, status: 'initialized', approved_version: readyInitialization.version,
  approved_digest: readyInitialization.digest, approved_baseline: readyInitialization.result!.baseline };
const snapshot = {
  ...centerSnapshot, initialization: initialized,
  automation: { ...centerSnapshot.automation, enabled: true, auto_approve_tasks: true },
  planning_document: { ...emptyGoal, version: 2, authorization_version: 3, approved_version: 2, approved_authorization_version: 3,
    objective: 'Goal', non_goals: 'Limits', acceptance: 'Pass tests', architecture: 'Architecture', directory_outline: 'src',
    requirement_ids: ['req'], allowed_roots: ['src'] },
  tasks: [draft], requirements: [{ id: 'req', version: 1, title: 'Requirement', body: '', created_at: '' }],
};
const target = { task_id: draft.id, task_version: draft.version, authorization_version: draft.authorization_version,
  contract_digest: 'a'.repeat(64) };
const run: PlanningRun & { draft_approval_explicit: boolean; draft_approval_targets: typeof target[] } = {
  id: 'plan-fixture', version: 1, generation: 1, state: 'queued', baseline_version: initialized.version,
  baseline_digest: initialized.digest, document_version: 2, authorization_version: 3, automation_version: 1,
  scope_request_id: '', execution_adapter: '', process_id: 0, working_directory: '', task_mapping: [], attempt: 0,
  max_retries: 1, grant_seconds: 30, elapsed_seconds: 0, lease_until: '', deadline: '', started_at: '',
  tree_stopped: false, settled: false, session_id: '', detail: '', task_ids: [], draft_approval_explicit: true,
  draft_approval_targets: [target],
};

function show(overrides: Partial<Snapshot> = {}, task = draft, stale = false) {
  const client = new ApiClient('fixture');
  const refresh = vi.fn();
  const snapshotProps = { ...snapshot, ...overrides };
  return { client, refresh, ...render(<LeaderDraftAssessment task={task} snapshot={snapshotProps} client={client} refresh={refresh} stale={stale} />) };
}
describe('explicit Leader draft assessment', () => {
  it('does not trigger a model without Owner confirmation, sends only exact target and shows pending from actual receipt', async () => {
    const { client, refresh, rerender } = show();
    const write = vi.spyOn(client, 'write').mockResolvedValue(run);
    const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true);
    expect(write).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: '交给 Leader 评估' }));
    expect(write).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: '交给 Leader 评估' }));
    await waitFor(() => expect(write).toHaveBeenCalledExactlyOnceWith('/planning/evaluate', {
      expected_version: 2, text: expect.any(String), draft_approval_targets: [
        { task_id: draft.id, expected_version: 1, expected_authorization_version: 1 },
      ],
    }, undefined, {}, expect.any(Function), snapshot.project!.id));
    await screen.findByText(/已取得评估回执/);
    expect(screen.getByText(/等待正式决定/)).toBeTruthy();
    expect((screen.getByRole('button', { name: '交给 Leader 评估' }) as HTMLButtonElement).disabled).toBe(true);
    rerender(<LeaderDraftAssessment task={draft} snapshot={{ ...snapshot, planning_runs: [run] }} client={client} refresh={refresh} />);
    expect(screen.getByText(/评估待完成/)).toBeTruthy();
    expect(screen.getByRole('link', { name: '查看 Leader 评估记录' }).getAttribute('href')).toBe('#planning?id=plan-fixture');
    confirm.mockRestore();
  });
  it('requires current goal, baseline, switch, unpaused state and exact unused draft', () => {
    const { client, refresh, rerender } = show();
    const write = vi.spyOn(client, 'write');
    const disabledAutomation = { ...snapshot.automation, auto_approve_tasks: false };
    const cases: [Snapshot, Task, boolean][] = [
      [{ ...snapshot, automation: disabledAutomation }, draft, false],
      [{ ...snapshot, project: { ...snapshot.project!, paused: true } }, draft, false],
      [{ ...snapshot, initialization: readyInitialization }, draft, false],
      [{ ...snapshot, planning_document: { ...snapshot.planning_document, approved_authorization_version: 1 } }, draft, false],
      [{ ...snapshot, planning_runs: [run] }, draft, false],
      [snapshot, { ...draft, generation: 1 }, false],
      [snapshot, draft, true],
    ];
    for (const [value, task, stale] of cases) {
      rerender(<LeaderDraftAssessment task={task} snapshot={value} client={client} refresh={refresh} stale={stale} />);
      const button = screen.getByRole('button', { name: '交给 Leader 评估' });
      expect((button as HTMLButtonElement).disabled).toBe(true);
      fireEvent.click(button);
    }
    expect(write).not.toHaveBeenCalled();
  });
  it('shows only exact settled decision, never treats model approve text as approval receipt', () => {
    const deferred = { ...run, state: 'succeeded', tree_stopped: true, settled: true,
      pending_result: { reply: 'answer', ready: true, missing_items: [], clarifications: [], tasks: [], scopes: [], major_decisions: [],
        task_approvals: [{ task_id: draft.id, expected_version: 1, expected_authorization_version: 1,
          contract_digest: target.contract_digest, decision: 'defer', reason: 'Need dependency evidence' }] } };
    const { client, refresh, rerender } = show({ planning_runs: [deferred] });
    expect(screen.getByText(/Leader 建议暂缓：Need dependency evidence/)).toBeTruthy();
    const approve = { ...deferred, pending_result: { ...deferred.pending_result,
      task_approvals: [{ ...deferred.pending_result.task_approvals[0], decision: 'approve' }] } };
    rerender(<LeaderDraftAssessment task={draft} snapshot={{ ...snapshot, planning_runs: [approve], events: [{
      sequence: 1, time: '', kind: 'task.leader_approval_deferred', actor: 'leader', object_id: draft.id,
      detail: 'planning_run=plan-fixture; current task admission gate rejected draft',
    }] }} client={client} refresh={refresh} />);
    expect(screen.getByText(/当前任务准入检查未通过/)).toBeTruthy();
    expect(screen.queryByText(/Leader 已批准/)).toBeNull();
    rerender(<LeaderDraftAssessment task={{ ...draft, version: 2 }} snapshot={{ ...snapshot, planning_runs: [deferred] }} client={client} refresh={refresh} />);
    expect(screen.queryByText(/Need dependency evidence/)).toBeNull();
  });
  it('reuses idempotency key on uncertain same-request retry', async () => {
    const fetcher = vi.fn().mockRejectedValueOnce(new Error('network interrupted'))
      .mockResolvedValueOnce(new Response(JSON.stringify(run), { status: 200 }));
    vi.stubGlobal('fetch', fetcher);
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true);
    show();
    fireEvent.click(screen.getByRole('button', { name: '交给 Leader 评估' }));
    await screen.findByText(/上次请求回执未确认/);
    fireEvent.click(screen.getByRole('button', { name: '重试核对 Leader 评估请求' }));
    await screen.findByText(/已取得评估回执/);
    expect(fetcher.mock.calls[0][1].headers['Idempotency-Key']).toBe(fetcher.mock.calls[1][1].headers['Idempotency-Key']);
    expect(fetcher.mock.calls[0][1].body).toBe(fetcher.mock.calls[1][1].body);
    vi.unstubAllGlobals();
    confirm.mockRestore();
  });
  it('keeps existing Owner manual approval button in real task detail', () => {
    render(<Tasks snapshot={snapshot} initialId={draft.id} client={new ApiClient('fixture')} refresh={vi.fn()} />);
    expect(screen.getByRole('button', { name: '批准执行' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '交给 Leader 评估' })).toBeTruthy();
  });
});
