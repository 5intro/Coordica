import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { ApiClient } from '../api/client';
import type { DocumentProposal, DocumentProposals, Snapshot } from '../api.generated';
import { centerProject, centerSnapshot } from '../test/connectionInfo';
import { readyInitialization } from '../test/initialization';
import { ProjectDocuments } from './ProjectDocuments';

const digest = readyInitialization.digest;
const pending: DocumentProposal = {
  id: 'doc_one', project_id: centerProject.id, state: 'pending', version: 1, current: true,
  leader_run_id: 'plan_one', leader_generation: 1, leader_attempt: 0, goal_version: 2, authorization_version: 1,
  baseline_digest: digest, baseline_version: readyInitialization.version, base_document_version: 0,
  source: { id: 'req_one', content_revision: 3, content_digest: 'd'.repeat(64), scope_digest: 'a'.repeat(64) },
  title: '文件导出说明', body: '以简体中文显示标题。', reason: '方便团队核对。', impact: '仅涉及导出说明。',
  digest: 'f'.repeat(64), created_at: '2026-12-16T00:00:00Z',
};
const accepted: DocumentProposal = {
  ...pending, version: 2, current: false, state: 'accepted',
  decision: { action: 'accept', actor_id: 'reviewer', decided_at: '2026-12-16T00:04:00Z', document_version: 1 },
};
function listing(...proposals: DocumentProposal[]): DocumentProposals {
  return { project_id: proposals[0].project_id, document_version: proposals[0].decision?.document_version ?? 0, proposals };
}
function snapshot(id = centerProject.id): Snapshot {
  return {
    ...centerSnapshot, project: { ...centerProject, id },
    initialization: {
      ...readyInitialization, status: 'initialized', approved_version: readyInitialization.version,
      approved_baseline: { ...readyInitialization.result!.baseline, requirements: '执行基线原文' }, approved_digest: digest,
    },
    events: [{ kind: 'initialization.confirmed', object_id: id, detail: digest, sequence: 4, actor: 'owner', time: pending.created_at }],
  };
}
afterEach(() => vi.unstubAllGlobals());

async function openProposal(title = pending.title) {
  const item = await screen.findByText(title);
  fireEvent.click(item);
  return within(item.closest('details')!);
}

it('sends one pinned decision on repeated keyboard activation, then shows the receipt without changing the baseline', async () => {
  const other = { ...pending, title: '同版的另一个补充', id: 'doc_other', digest: 'c'.repeat(64) };
  let finish!: (response: Response) => void;
  const fetcher = vi.fn().mockResolvedValueOnce(Response.json(listing(pending, other)))
    .mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  vi.stubGlobal('fetch', fetcher);
  render(<ProjectDocuments client={new ApiClient('owner')} snapshot={snapshot()} />);
  const row = await openProposal();
  for (const text of [pending.body, pending.reason, pending.impact]) expect(row.getByText(text)).toBeTruthy();
  expect(row.getByRole('link', { name: '查看来源需求 v3' }).getAttribute('href')).toBe('#requirements?id=req_one&revision=3');
  const accept = row.getByRole('button', { name: '采纳补充' });
  const sendBack = row.getByRole('button', { name: '退回提案' });
  // Native keyboard activation of a button produces a click with detail 0.
  fireEvent.click(accept, { detail: 0 });
  fireEvent.click(accept, { detail: 0 });
  fireEvent.click(sendBack);
  expect(fetcher).toHaveBeenCalledTimes(2);
  const [url, init] = fetcher.mock.calls[1];
  expect(url).toBe('/api/v1/documents/proposals/decide');
  expect(init.method).toBe('POST');
  expect(init.headers['Idempotency-Key']).toBeTruthy();
  expect(JSON.parse(init.body)).toEqual({
    project_id: centerProject.id, proposal_id: pending.id, expected_version: pending.version, digest: pending.digest, action: 'accept',
  });
  await act(async () => finish(Response.json(accepted)));
  expect(row.getByText('已采纳 · 补充 v1')).toBeTruthy();
  expect(row.getByText(/reviewer/)).toBeTruthy();
  expect(row.queryByRole('button')).toBeNull();
  expect(screen.getByText('执行基线原文')).toBeTruthy();
  const next = await openProposal(other.title);
  expect(next.getByRole('button', { name: '采纳补充' })).toHaveProperty('disabled', true);
});

it('retains read-only evidence while disconnected and only allows returning a stale proposal after a fresh read', async () => {
  const client = new ApiClient('owner');
  const read = vi.spyOn(client, 'read').mockResolvedValueOnce(listing(pending)).mockResolvedValueOnce(listing({ ...pending, current: false }));
  const write = vi.spyOn(client, 'write').mockResolvedValue({
    ...pending, current: false, state: 'returned', version: 2,
    decision: { ...accepted.decision, action: 'return', document_version: 0 },
  });
  const view = render(<ProjectDocuments client={client} snapshot={snapshot()} />);
  const row = await openProposal();
  view.rerender(<ProjectDocuments client={client} snapshot={snapshot()} snapshotStale />);
  expect(row.getByText(pending.body)).toBeTruthy();
  for (const button of row.getAllByRole('button')) expect(button).toHaveProperty('disabled', true);
  expect(read).toHaveBeenCalledTimes(1);
  view.rerender(<ProjectDocuments client={client} snapshot={snapshot()} />);
  await row.findByText('当前不可采纳');
  const accept = row.getByRole('button', { name: '采纳补充' });
  expect(accept).toHaveProperty('disabled', true);
  fireEvent.click(accept);
  fireEvent.click(row.getByRole('button', { name: '退回提案' }));
  await row.findByText('已退回');
  expect(write).toHaveBeenCalledTimes(1);
  expect(write.mock.calls[0][1]).toMatchObject({ action: 'return', proposal_id: pending.id, digest: pending.digest });
  expect(row.queryByRole('button')).toBeNull();
});

it.each(['lost', 'wrong receipt'])('requires a read-back instead of resending when the decision is %s', async fault => {
  const fetcher = vi.fn().mockResolvedValueOnce(Response.json(listing(pending)));
  if (fault === 'lost') fetcher.mockRejectedValueOnce(new TypeError('offline'));
  else fetcher.mockResolvedValueOnce(Response.json({ ...accepted, digest: 'c'.repeat(64) }));
  fetcher.mockResolvedValueOnce(Response.json(listing(accepted)));
  vi.stubGlobal('fetch', fetcher);
  render(<ProjectDocuments client={new ApiClient('owner')} snapshot={snapshot()} />);
  const row = await openProposal();
  fireEvent.click(row.getByRole('button', { name: '采纳补充' }));
  await screen.findByText(/决定回执未确认/);
  expect(row.queryByText(/已采纳/)).toBeNull();
  for (const button of row.getAllByRole('button')) expect(button).toHaveProperty('disabled', true);
  expect(fetcher).toHaveBeenCalledTimes(2);
  fireEvent.click(screen.getByRole('button', { name: '刷新提案' }));
  await row.findByText('已采纳 · 补充 v1');
  expect(fetcher.mock.calls.map(([url, init]) => [url, init.method ?? 'GET'])).toEqual([
    ['/api/v1/documents/proposals', 'GET'], ['/api/v1/documents/proposals/decide', 'POST'], ['/api/v1/documents/proposals', 'GET'],
  ]);
});

it('drops late write and read results across projects, including when proposal IDs are reused', async () => {
  const client = new ApiClient('owner');
  let lateRead!: (value: DocumentProposals) => void;
  const nextProject = { ...pending, title: '其他项目', project_id: 'other' };
  vi.spyOn(client, 'read').mockResolvedValueOnce(listing(pending)).mockImplementationOnce(() => new Promise(resolve => { lateRead = resolve; }))
    .mockResolvedValueOnce(listing({ ...nextProject, title: '当前项目', project_id: 'current' }));
  let lateWrite!: (value: DocumentProposal) => void;
  vi.spyOn(client, 'write').mockImplementationOnce(() => new Promise(resolve => { lateWrite = resolve; }));
  const view = render(<ProjectDocuments client={client} snapshot={snapshot()} />);
  fireEvent.click((await openProposal()).getByRole('button', { name: '采纳补充' }));
  view.rerender(<ProjectDocuments client={client} snapshot={snapshot('other')} />);
  expect(screen.queryByText(pending.title)).toBeNull();
  view.rerender(<ProjectDocuments client={client} snapshot={snapshot('current')} />);
  await screen.findByText('当前项目');
  await act(async () => { lateRead(listing(nextProject)); lateWrite(accepted); });
  expect(screen.queryByText(/reviewer|其他项目/)).toBeNull();
  expect(screen.getByText('当前项目')).toBeTruthy();
});

it.each([
  { problem: 'cross-project', result: listing({ ...pending, project_id: 'other' }) },
  { problem: 'duplicate proposal ID', result: listing(pending, { ...pending, digest: 'a'.repeat(64) }) },
])('fails closed for a $problem response and only retries the list on demand', async ({ result }) => {
  const client = new ApiClient('owner');
  const read = vi.spyOn(client, 'read').mockResolvedValueOnce(result).mockResolvedValueOnce(listing(pending));
  const write = vi.spyOn(client, 'write');
  render(<ProjectDocuments client={client} snapshot={snapshot()} />);
  await screen.findByText('无法核对当前项目的文档补充记录。');
  expect(screen.queryByText(pending.title)).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: '刷新提案' }));
  await screen.findByText(pending.title);
  expect(read).toHaveBeenCalledTimes(2);
  expect(write).not.toHaveBeenCalled();
});

it('waits for the original decision when reopening the same project before the POST finishes', async () => {
  const client = new ApiClient('owner');
  let finish!: (receipt: DocumentProposal) => void;
  const read = vi.spyOn(client, 'read').mockResolvedValueOnce(listing(pending)).mockResolvedValueOnce(listing(accepted));
  const write = vi.spyOn(client, 'write').mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  const view = render(<ProjectDocuments client={client} snapshot={snapshot()} />);
  fireEvent.click((await openProposal()).getByRole('button', { name: '采纳补充' }));
  view.unmount();
  render(<ProjectDocuments client={client} snapshot={snapshot()} />);
  expect(read).toHaveBeenCalledTimes(1);
  expect(screen.queryByText('退回提案')).toBeNull();
  await act(async () => finish(accepted));
  expect(read).toHaveBeenCalledTimes(2);
  const row = await openProposal();
  expect(row.getByText('已采纳 · 补充 v1')).toBeTruthy();
  expect(row.queryByText('退回提案')).toBeNull();
  expect(write).toHaveBeenCalledTimes(1);
});
