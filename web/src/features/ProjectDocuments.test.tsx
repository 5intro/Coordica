import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { Event, Initialization } from '../api.generated';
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
  it('shows the confirmed contents and the receipt for exactly their digest and project', () => {
    const events = [{ ...receipt, actor: 'different-project', object_id: 'project-other' },
      { ...receipt, actor: 'different-version', detail: 'd'.repeat(64) }, receipt];
    render(<ProjectDocuments snapshot={{ ...centerSnapshot, initialization, events, initialization_source_verified: true }} />);
    expect(screen.getByText(contents.requirements)).toBeTruthy();
    const confirmation = screen.getByRole('region', { name: '确认记录' });
    expect(within(confirmation).getByText(receipt.actor)).toBeTruthy();
    expect(within(confirmation).getByText('#15')).toBeTruthy();
    expect(within(confirmation).queryByText('different-project')).toBeNull();
    expect(within(confirmation).queryByText('different-version')).toBeNull();
    expect(screen.getByText(/内容版本 v2/)).toBeTruthy();
    expect(screen.getByText('已核对原需求版本')).toBeTruthy();
  });

  it('preserves the published text when the matching event or requirement evidence cannot be found', () => {
    render(<ProjectDocuments snapshot={{ ...centerSnapshot, initialization, initialization_source_verified: false,
      events: [{ ...receipt, detail: 'd'.repeat(64) }] }} />);
    expect(screen.getByText(contents.requirements)).toBeTruthy();
    expect(screen.getByText('当前快照没有此版本的确认事件。')).toBeTruthy();
    expect(screen.getByText('无法核对原需求版本')).toBeTruthy();
    expect(screen.getByText('req_original')).toBeTruthy();
    expect(screen.queryByText(receipt.actor)).toBeNull();
  });

  it.each([
    { current: readyInitialization, reason: '当前项目约定尚未确认' },
    { current: { ...initialization, approved_digest: '' }, reason: '已确认约定的版本证据不完整' },
    { current: { ...initialization, approved_version: 1 }, reason: '已确认约定的版本证据不完整' },
  ])('keeps documents empty when $reason', ({ current, reason }) => {
    render(<ProjectDocuments snapshot={{ ...centerSnapshot, initialization: current, events: [receipt] }} />);
    expect(screen.getByRole('heading', { name: reason })).toBeTruthy();
    expect(screen.queryByText(contents.requirements)).toBeNull();
    expect(screen.queryByText(receipt.actor)).toBeNull();
    expect(screen.getByRole('link', { name: '查看项目准备' }).getAttribute('href')).toBe('#initialization');
  });
});
