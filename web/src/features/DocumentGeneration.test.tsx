import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { DocumentProposal, PlanningRun, Requirement, Snapshot } from '../api.generated';
import { ApiClient } from '../api/client';
import { centerProject, centerSnapshot } from '../test/connectionInfo';
import { readyInitialization } from '../test/initialization';
import { emptyGoal, Planning } from './Planning';
import { ProjectDocuments } from './ProjectDocuments';

const source: Requirement = {
  id: 'req_export', title: '导出报表', body: '在标题中显示导出日期。', version: 5, content_revision: 3, created_at: '',
};
const goal = {
  ...emptyGoal, version: 7, approved_version: 7, admitted_document_version: 7, status: 'admitted',
  authorization_version: 4, approved_authorization_version: 4, admitted_authorization_version: 4,
  requirement_ids: [source.id, 'withdrawn'],
};
const current: Snapshot = {
  ...centerSnapshot, planning_document: goal, automation: { ...centerSnapshot.automation, version: 9 },
  requirements: [source, { ...source, id: 'withdrawn', state: 'withdrawn' }, { ...source, id: 'unrelated' }],
  initialization: { ...readyInitialization, status: 'initialized', approved_version: readyInitialization.version,
    approved_baseline: readyInitialization.result!.baseline, approved_digest: readyInitialization.digest },
  events: [{ kind: 'initialization.confirmed', object_id: centerProject.id, detail: readyInitialization.digest, sequence: 3, actor: 'owner', time: '' }],
};
const reference = { kind: 'requirement', id: source.id, version: 5, revision: 3, stamp: 'a'.repeat(64) };
const context = { current: { available: true, state: 'active', stale: false, reference } };
const listing = { project_id: centerProject.id, document_version: 2, proposals: [] };
const binding = { id: source.id, content_revision: 3, content_digest: 'c'.repeat(64), scope_digest: 'd'.repeat(64) };
const queued: PlanningRun = {
  id: 'plan_one', purpose: 'document_proposal', document_binding: { source: binding, base_document_version: 2 },
  baseline_version: readyInitialization.version, baseline_digest: readyInitialization.digest, document_version: 7,
  authorization_version: 4, automation_version: 9, generation: 1, state: 'queued', scope_request_id: '',
  version: 1, execution_adapter: '', process_id: 0, working_directory: '', task_mapping: [], attempt: 0, max_retries: 0, grant_seconds: 0,
  elapsed_seconds: 0, lease_until: '', deadline: '', started_at: '', tree_stopped: false, settled: false, session_id: '', detail: '', task_ids: [],
};
const proposal: DocumentProposal = {
  id: 'doc_one', project_id: centerProject.id, state: 'pending', version: 1, current: true,
  leader_run_id: queued.id, leader_generation: 1, leader_attempt: 0, goal_version: 7, authorization_version: 4,
  baseline_digest: queued.baseline_digest, baseline_version: queued.baseline_version, base_document_version: 2,
  source: binding, title: '报表日期说明', body: '标题需要日期。', reason: '区分当天报表。', impact: '只影响标题。',
  digest: 'f'.repeat(64), created_at: '2026-12-16T00:00:00Z',
};
const generate = () => screen.getByRole('button', { name: '生成补充提案' });
async function choose() {
  const select = await screen.findByRole<HTMLSelectElement>('combobox', { name: '补充来源需求' });
  expect(select.value).toBe('');
  expect(select.options.length).toBe(2);
  expect(select.options[1].textContent).toContain('导出报表 · v3 · req_export');
  fireEvent.change(select, { target: { value: select.options[1].value } });
}

afterEach(() => vi.unstubAllGlobals());

it('pins exactly one selected revision on explicit activation, waits for the run and reads its proposal once', async () => {
  const client = new ApiClient('owner');
  const fetcher = vi.fn().mockResolvedValueOnce(Response.json(listing)).mockResolvedValueOnce(Response.json(context))
    .mockResolvedValueOnce(Response.json(queued)).mockResolvedValueOnce(Response.json({ ...listing, proposals: [proposal] }));
  vi.stubGlobal('fetch', fetcher);
  const view = render(<ProjectDocuments client={client} snapshot={current} />);
  await choose();
  expect(fetcher).toHaveBeenCalledTimes(1);
  expect(screen.getByRole('link', { name: '核对所选需求原文' }).getAttribute('href')).toBe('#requirements?id=req_export&revision=3');
  expect(screen.getByText(/使用一次现有 Leader 规划额度/)).toBeTruthy();
  fireEvent.click(generate(), { detail: 0 });
  fireEvent.click(generate(), { detail: 0 });
  await screen.findByText(/已受理，等待中心更新规划记录/);
  expect(generate()).toHaveProperty('disabled', true);
  expect(JSON.parse(fetcher.mock.calls[1][1].body)).toEqual({ anchor: { kind: 'requirement', id: source.id }, limit: 1 });
  const [, request] = fetcher.mock.calls[2];
  expect(request.headers['Idempotency-Key']).toBeTruthy();
  expect(JSON.parse(request.body)).toEqual({
    project_id: centerProject.id, goal_version: 7, authorization_version: 4, automation_version: 9,
    baseline_digest: queued.baseline_digest, baseline_version: queued.baseline_version, base_document_version: 2, source: reference,
  });
  const update = (run: PlanningRun) => view.rerender(<ProjectDocuments client={client} snapshot={{ ...current, planning_runs: [run] }} />);
  update(queued);
  await screen.findByText(/已排队，等待 Leader/);
  update({ ...queued, state: 'running' });
  expect(screen.getByText(/Leader 正在生成/)).toBeTruthy();
  const success = { ...queued, state: 'succeeded', tree_stopped: true, settled: true };
  update(success);
  await screen.findByText(proposal.title);
  update({ ...success });
  await choose();
  expect(screen.getByText(/已有待审提案/)).toBeTruthy();
  expect(generate()).toHaveProperty('disabled', true);
  expect(fetcher.mock.calls.map(([path]) => path)).toEqual([
    '/api/v1/documents/proposals', '/api/v1/work/context', '/api/v1/documents/proposals/generate', '/api/v1/documents/proposals',
  ]);
});

it('rejects a mismatched reference and drops a late lookup on revision or authority change', async () => {
  const client = new ApiClient('owner');
  vi.spyOn(client, 'read').mockResolvedValue(listing);
  const write = vi.spyOn(client, 'write');
  let finish!: (value: unknown) => void;
  vi.spyOn(client, 'query').mockResolvedValueOnce({ current: { ...context.current, reference: { ...reference, revision: 4 } } })
    .mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const view = render(<ProjectDocuments client={client} snapshot={current} />);
  await choose();
  fireEvent.click(generate());
  await screen.findByText(/无法核对所选需求版本/);
  fireEvent.click(generate());
  view.rerender(<ProjectDocuments client={client} snapshot={{ ...current, requirements: [{ ...source, version: 6, content_revision: 4 }] }} />);
  await act(async () => finish(context));
  expect(generate()).toHaveProperty('disabled', true);
  view.rerender(<ProjectDocuments client={client} snapshot={{ ...current, planning_document: { ...goal, admitted_authorization_version: 3 } }} />);
  expect(screen.queryByRole('combobox')).toBeNull();
  view.rerender(<ProjectDocuments client={client} snapshot={{ ...current, project: { ...centerProject, paused: true } }} />);
  expect(screen.queryByRole('combobox')).toBeNull();
  expect(write).not.toHaveBeenCalled();
});

it.each(['lost', 'wrong source'])('keeps the generation locked across navigation when the reply is %s', async fault => {
  const client = new ApiClient('owner');
  const older = { ...queued, id: 'old_run', state: 'failed', settled: true, tree_stopped: true };
  const original = { ...current, planning_runs: [older] };
  const fetcher = vi.fn().mockResolvedValueOnce(Response.json(listing)).mockResolvedValueOnce(Response.json(context));
  if (fault === 'lost') fetcher.mockRejectedValueOnce(new TypeError('offline'));
  else fetcher.mockResolvedValueOnce(Response.json({ ...queued, document_binding: { ...queued.document_binding, source: { ...binding, id: 'wrong' } } }));
  fetcher.mockResolvedValueOnce(Response.json(listing));
  vi.stubGlobal('fetch', fetcher);
  const view = render(<ProjectDocuments client={client} snapshot={original} />);
  await choose();
  fireEvent.click(generate());
  await screen.findByText(/生成请求回执未确认/);
  view.unmount();
  const reopened = render(<ProjectDocuments client={client} snapshot={original} />);
  await screen.findByText(/生成请求回执未确认/);
  expect(screen.getByRole('combobox')).toHaveProperty('disabled', true);
  const unrelated = { ...queued, id: 'chat', purpose: 'consultation', state: 'succeeded', settled: true, tree_stopped: true };
  reopened.rerender(<ProjectDocuments client={client} snapshot={{ ...current, planning_runs: [older, unrelated] }} />);
  expect(screen.getByText(/生成请求回执未确认/)).toBeTruthy();
  reopened.rerender(<ProjectDocuments client={client} snapshot={{ ...current, planning_runs: [older, unrelated, { ...queued, state: 'unknown_live' }] }} />);
  await screen.findByText(/生成状态未确认/);
  expect(screen.getByRole('link', { name: '查看规划记录' }).getAttribute('href')).toBe('#planning?id=plan_one');
  await choose();
  expect(generate()).toHaveProperty('disabled', true);
  expect(fetcher).toHaveBeenCalledTimes(4);
});

it('uses a fresh key for an explicit new attempt after reconciling a lost receipt to a failed run', async () => {
  const client = new ApiClient('owner');
  const fetcher = vi.fn().mockResolvedValueOnce(Response.json(listing)).mockResolvedValueOnce(Response.json(context))
    .mockRejectedValueOnce(new TypeError('offline')).mockResolvedValueOnce(Response.json(context))
    .mockResolvedValueOnce(Response.json({ ...queued, id: 'plan_two' }));
  vi.stubGlobal('fetch', fetcher);
  const view = render(<ProjectDocuments client={client} snapshot={current} />);
  await choose();
  fireEvent.click(generate());
  await screen.findByText(/生成请求回执未确认/);
  const failed = { ...queued, state: 'failed', settled: true, tree_stopped: true };
  view.rerender(<ProjectDocuments client={client} snapshot={{ ...current, planning_runs: [failed] }} />);
  await screen.findByText(/生成失败，请核对规划记录/);
  await choose();
  expect(fetcher).toHaveBeenCalledTimes(3);
  fireEvent.click(generate());
  await screen.findByText(/已受理，等待中心更新规划记录/);
  const writes = fetcher.mock.calls.filter(([path]) => path === '/api/v1/documents/proposals/generate');
  expect(writes).toHaveLength(2);
  expect(writes[0][1].body).toBe(writes[1][1].body);
  const keys = writes.map(([, init]) => init.headers['Idempotency-Key']);
  expect(keys.every(Boolean)).toBe(true);
  expect(keys[1]).not.toBe(keys[0]);
});

it('ignores other scopes and cancels verification on disconnect, with no automatic write on return', async () => {
  const client = new ApiClient('owner');
  vi.spyOn(client, 'read').mockResolvedValue(listing);
  const write = vi.spyOn(client, 'write');
  let finish!: (value: unknown) => void;
  const query = vi.spyOn(client, 'query').mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const snapshot = { ...current, planning_runs: [{ ...queued, document_version: 3 }, { ...queued, purpose: 'consultation' }] };
  const view = render(<ProjectDocuments client={client} snapshot={snapshot} />);
  await choose();
  fireEvent.click(generate());
  view.rerender(<ProjectDocuments client={client} snapshot={snapshot} snapshotStale />);
  expect(query.mock.calls[0][2]?.aborted).toBe(true);
  await act(async () => finish(context));
  view.rerender(<ProjectDocuments client={client} snapshot={snapshot} />);
  await waitFor(() => expect(generate()).toHaveProperty('disabled', false));
  expect(write).not.toHaveBeenCalled();
});

it('distinguishes a document run from a normal planning evaluation', () => {
  render(<Planning client={new ApiClient('owner')} snapshot={{ ...current, planning_runs: [queued] }} refresh={vi.fn()} />);
  expect(screen.getByText(/用途：生成文档补充提案/)).toBeTruthy();
  expect(screen.queryByText(/用途：执行规划评估/)).toBeNull();
});
