import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { centerSnapshot } from '../test/connectionInfo';
import { readyInitialization } from '../test/initialization';
import { localRun, localTask } from '../test/nodeSnapshot';
import { ProjectBrief, RecentReceipt } from './OverviewHighlights';

describe('project brief', () => {
  it('counts completed work without cancelled tasks or rounding up unfinished work', () => {
    const tasks = Array.from({ length: 202 }, (_, i) => ({
      ...localTask, id: String(i), state: i === 0 ? 'verified' : i === 1 ? 'cancelled' : i === 2 ? 'awaiting_integration' : 'integrated',
    }));
    render(<ProjectBrief snapshot={{ ...centerSnapshot, tasks }} stale={false} />);
    const meter = screen.getByRole('meter', { name: '任务完成度' });
    expect(meter.getAttribute('aria-valuenow')).toBe('200');
    expect(meter.getAttribute('aria-valuemax')).toBe('201');
    expect(meter.textContent).toBe('99%');
  });

  it('uses no percentage when there is no work to count', () => {
    const view = render(<ProjectBrief snapshot={centerSnapshot} stale={false} />);
    expect(screen.queryByRole('meter')).toBeNull();
    expect(screen.getByRole('link', { name: '打开任务池' }).getAttribute('href')).toBe('#tasks');
    view.rerender(<ProjectBrief snapshot={{ ...centerSnapshot, tasks: [{ ...localTask, state: 'cancelled' }] }} stale={false} />);
    expect(screen.queryByRole('meter')).toBeNull();
    expect(screen.getByText('任务均已取消')).toBeTruthy();
  });

  it('links to documents but only calls a matching baseline confirmed', () => {
    const digest = 'd'.repeat(64);
    const initialization = {
      ...readyInitialization, status: 'initialized', approved_version: readyInitialization.version, approved_digest: digest,
      approved_baseline: readyInitialization.result!.baseline, digest,
    };
    const snapshot = { ...centerSnapshot, initialization };
    const view = render(<ProjectBrief snapshot={snapshot} stale={false} />);
    const documents = screen.getByRole('link', { name: /项目文档/ });
    expect(documents.getAttribute('href')).toBe('#documents');
    expect(documents.textContent).toContain('确认版 v' + initialization.version);
    expect(screen.getByText('已确认约定 · 需求')).toBeTruthy();
    expect(screen.getByText(initialization.approved_baseline.requirements)).toBeTruthy();
    view.rerender(<ProjectBrief snapshot={snapshot} stale />);
    expect(documents.textContent).toContain('上次确认');
    view.rerender(<ProjectBrief snapshot={{ ...snapshot, initialization: { ...initialization, digest: 'a'.repeat(64) } }} stale={false} />);
    expect(documents.textContent).not.toContain('确认版');
    expect(screen.queryByText(initialization.approved_baseline.requirements)).toBeNull();
  });
});

describe('recent run receipt', () => {
  const receipt = { kind: 'run.completed', actor: 'runner', time: '2026-11-14T07:10:02Z', sequence: 8, object_id: 'old:run', detail: 'internal' };
  const historical = { ...localRun, id: receipt.object_id, state: 'failed', quiescent: true };
  const snapshot = {
    ...centerSnapshot, tasks: [localTask], runs: [historical, localRun],
    events: [{ ...receipt, sequence: 9, kind: 'run.claimed', object_id: localRun.id }, receipt,
      { ...receipt, sequence: 7, object_id: 'earlier' }],
  };
  it('follows the original receipt sequence and ID even after a new assignment', () => {
    render(<RecentReceipt snapshot={snapshot} stale={false} />);
    const region = within(screen.getByRole('region', { name: '最近 Runner 回执' }));
    expect(region.getByRole('link', { name: /失败/ }).getAttribute('href')).toBe('#runs?id=old%3Arun');
    expect(region.queryByText('internal')).toBeNull();
  });

  it('does not infer completion from an event or substitute an unrelated Run when evidence leaves the window', () => {
    const runs = [{ ...historical, quiescent: false, state: 'lost' }];
    const view = render(<RecentReceipt snapshot={{ ...snapshot, runs }} stale />);
    expect(screen.getByText('上次读到的回执')).toBeTruthy();
    expect(screen.getByRole('link', { name: /停止未确认/ })).toBeTruthy();
    view.rerender(<RecentReceipt snapshot={{ ...snapshot, runs: [localRun] }} stale={false} />);
    expect(screen.queryByRole('link')).toBeNull();
    view.rerender(<RecentReceipt snapshot={{ ...snapshot, events: null }} stale={false} />);
    expect(screen.queryByRole('link')).toBeNull();
  });
});
