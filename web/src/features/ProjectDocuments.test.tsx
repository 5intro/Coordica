import { act, render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { Event, Initialization, Requirement } from '../api.generated';
import { ApiClient, ApiError } from '../api/client';
import { ConfirmationAudit } from './Audit';
import { centerSnapshot } from '../test/connectionInfo';
import { readyInitialization } from '../test/initialization';
import { ProjectDocuments } from './ProjectDocuments';

const digest = 'b'.repeat(64);
const contents = { ...readyInitialization.result!.baseline, requirements: 'Fixed baseline contents' };
const initialization: Initialization = {
  ...readyInitialization, status: 'initialized', approved_version: readyInitialization.version,
  approved_digest: digest, approved_baseline: contents, digest,
  source_requirement: { id: 'req_original', content_revision: 2, content_digest: 'a'.repeat(64), scope_digest: 'c'.repeat(64) },
};
const receipt: Event = {
  kind: 'initialization.confirmed', object_id: centerSnapshot.project!.id, detail: digest,
  actor: 'project-owner', time: '2026-12-10T01:00:00Z', sequence: 15,
};

describe('project documents', () => {
  it('shows the confirmed contents and receipt without extra confirmation reads or an empty supplement panel', async () => {
    const events = [{ ...receipt, actor: 'different-project', object_id: 'project-other' },
      { ...receipt, actor: 'different-version', detail: 'd'.repeat(64) }, receipt];
    const client = new ApiClient('');
    const read = vi.spyOn(client, 'read').mockResolvedValue({ project_id: receipt.object_id, document_version: 0, proposals: [] });
    await act(async () => {
      render(<ProjectDocuments client={client} snapshot={{ ...centerSnapshot, initialization, events, initialization_source_verified: true }} />);
    });
    expect(screen.getByText(contents.requirements)).toBeTruthy();
    const confirmation = screen.getByRole('region', { name: '确认记录' });
    expect(within(confirmation).getByText(receipt.actor)).toBeTruthy();
    expect(within(confirmation).getByText('#15')).toBeTruthy();
    expect(within(confirmation).getByRole('link').getAttribute('href')).toBe('#audit?id=15');
    expect(read).toHaveBeenCalledExactlyOnceWith('/documents/proposals', expect.any(AbortSignal));
    expect(screen.queryByRole('heading', { name: '文档补充提案' })).toBeNull();
    expect(within(confirmation).queryByText('different-project')).toBeNull();
    expect(within(confirmation).queryByText('different-version')).toBeNull();
    expect(screen.getByText(/内容版本 v2/)).toBeTruthy();
    expect(screen.getByText('已核对原需求版本')).toBeTruthy();
  });

  it('distinguishes the confirmed source from a later revision and withholds a stale current revision', () => {
    const requirement: Requirement = { id: 'req_original', version: 7, content_revision: 2,
      title: 'Requirement', body: 'Requirement text', created_at: '' };
    const snapshot = { ...centerSnapshot, initialization, events: [receipt], initialization_source_verified: true };
    const client = new ApiClient('');
    vi.spyOn(client, 'read').mockResolvedValue({ project_id: receipt.object_id, document_version: 0, proposals: [] });
    const view = render(<ProjectDocuments client={client} snapshot={{ ...snapshot, requirements: [requirement] }} />);
    const source = within(screen.getByRole('region', { name: '访谈来源' }));
    const original = '#requirements?id=req_original&revision=2';
    expect(source.getByText('当前需求版本为 v2。')).toBeTruthy();
    expect(source.getByRole('link', { name: '查看确认时引用的需求 v2' }).getAttribute('href')).toBe(original);
    expect(source.queryByRole('link', { name: /查看当前需求/ })).toBeNull();

    const revised = { ...snapshot, requirements: [{ ...requirement, content_revision: 3, body: 'Later request' }] };
    view.rerender(<ProjectDocuments client={client} snapshot={revised} />);
    expect(source.getByText('需求已更新至 v3。现行约定仍引用 v2。')).toBeTruthy();
    expect(source.getByRole('link', { name: '查看当前需求 v3' }).getAttribute('href')).toBe('#requirements?id=req_original&revision=3');
    expect(screen.queryByText('Later request')).toBeNull();

    view.rerender(<ProjectDocuments client={client} snapshot={revised} snapshotStale />);
    expect(source.getByText('暂时无法核对当前需求版本。')).toBeTruthy();
    expect(source.queryByRole('link', { name: /查看当前需求/ })).toBeNull();
    expect(source.getByRole('link', { name: '查看确认时引用的需求 v2' }).getAttribute('href')).toBe(original);
    expect(screen.getByText(contents.requirements)).toBeTruthy();
  });

  it('preserves the published text when the matching event or requirement evidence cannot be found', async () => {
    const client = new ApiClient('');
    vi.spyOn(client, 'read').mockRejectedValue(new ApiError('not_found', '', 404));
    render(<ProjectDocuments client={client} snapshot={{ ...centerSnapshot, initialization, initialization_source_verified: false,
      events: [{ ...receipt, detail: 'd'.repeat(64) }] }} />);
    expect(screen.getByText(contents.requirements)).toBeTruthy();
    expect(await screen.findByText('未找到此版本的确认记录。')).toBeTruthy();
    expect(screen.getByText('无法核对原需求版本')).toBeTruthy();
    expect(screen.getByText('req_original')).toBeTruthy();
    expect(screen.queryByText(receipt.actor)).toBeNull();
  });

  it('looks up only the current approval and links to the selected audit event outside the window', async () => {
    const client = new ApiClient('');
    const read = vi.spyOn(client, 'read').mockResolvedValue(receipt);
    const snapshot = { ...centerSnapshot, initialization, events: [] };
    const doc = render(<ProjectDocuments client={client} snapshot={snapshot} />);
    expect(await screen.findByText(receipt.actor)).toBeTruthy();
    expect(screen.getByRole('link', { name: '查看审计记录' }).getAttribute('href')).toBe('#audit?id=15');
    expect(read).toHaveBeenCalledWith(
      `/initialization/confirmation?project=${receipt.object_id}&version=${initialization.version}&digest=${digest}`,
      expect.any(AbortSignal));
    doc.unmount();
    const audit = render(<ConfirmationAudit snapshot={snapshot} client={client} sequence="15" snapshotStale={false} />);
    expect(await screen.findByText('#15')).toBeTruthy();
    audit.rerender(<ConfirmationAudit snapshot={snapshot} client={client} sequence="16" snapshotStale={false} />);
    expect(await screen.findByText('此序号不对应当前约定的确认记录。')).toBeTruthy();
    expect(screen.queryByText('#15')).toBeNull();
  });

  it('does not treat a mismatched or unavailable lookup as a valid approval', async () => {
    const client = new ApiClient('');
    vi.spyOn(client, 'read').mockResolvedValue({ ...receipt, detail: 'e'.repeat(64) });
    render(<ProjectDocuments client={client} snapshot={{ ...centerSnapshot, initialization, events: [] }} />);
    expect(await screen.findByText('暂时无法读取此版本的确认记录。')).toBeTruthy();
    expect(screen.queryByText(receipt.actor)).toBeNull();
    expect(screen.getByRole('link', { name: '查看近期审计' }).getAttribute('href')).toBe('#audit');
  });

  it.each([
    { current: readyInitialization, reason: '当前项目约定尚未确认' },
    { current: { ...initialization, approved_digest: '' }, reason: '已确认约定的版本证据不完整' },
    { current: { ...initialization, approved_version: 1 }, reason: '已确认约定的版本证据不完整' },
  ])('keeps documents empty when $reason', ({ current, reason }) => {
    render(<ProjectDocuments client={new ApiClient('')} snapshot={{ ...centerSnapshot, initialization: current, events: [receipt] }} />);
    expect(screen.getByRole('heading', { name: reason })).toBeTruthy();
    expect(screen.queryByText(contents.requirements)).toBeNull();
    expect(screen.queryByText(receipt.actor)).toBeNull();
    expect(screen.getByRole('link', { name: '查看项目准备' }).getAttribute('href')).toBe('#initialization');
  });
});
