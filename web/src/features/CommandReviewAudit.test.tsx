import { act, fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { Event } from '../api.generated';
import { ApiClient, ApiError } from '../api/client';
import { Audit, AuditPage } from './Audit';
import { CommandReviewAudit } from './CommandReviewAudit';

const id = 'review_' + 'a'.repeat(32);
const other = 'review_' + 'b'.repeat(32);
const request: Event = {
  sequence: 8, kind: 'runtime.command.requested', actor: 'trial-principal', time: '2026-12-16T00:00:00Z',
  object_id: id, detail: '',
};
const decision: Event = { ...request, sequence: 10, kind: 'runtime.command.decision_recorded' };
const expired: Event = { ...request, sequence: 11, kind: 'runtime.command.expired' };

describe('read-only command review audit', () => {
  it('links only the exact original review and allows pasting its ID outside the recent window', () => {
    const older = 'review_' + 'c'.repeat(32);
    render(<Audit events={[request, { ...decision, kind: 'task.approved', object_id: other, detail: 'note: ' + older }]} />);
    expect(screen.getByRole('link', { name: '核对命令回执' }).getAttribute('href')).toBe('#audit?id=' + id);
    const search = screen.getByRole('searchbox');
    fireEvent.change(search, { target: { value: '命令审批' } });
    expect(screen.getByText('命令审批 · 请求已记录')).toBeTruthy();
    fireEvent.change(search, { target: { value: 'review_c' } });
    expect(screen.queryByRole('link')).toBeNull();
    fireEvent.change(search, { target: { value: older } });
    expect(screen.getByText('task.approved')).toBeTruthy();
    expect(screen.getByRole('link', { name: '按完整编号核对命令回执' }).getAttribute('href')).toBe('#audit?id=' + older);
  });

  it('reads the original decision without inferring its direction or effect, then refreshes by GET only', async () => {
    const client = new ApiClient('');
    const read = vi.spyOn(client, 'read').mockResolvedValueOnce([request]).mockResolvedValueOnce([request, decision]);
    const write = vi.spyOn(client, 'write');
    const view = render(<CommandReviewAudit id={id} client={client} stale={false} />);
    expect(await screen.findByText('仅查到请求记录')).toBeTruthy();
    expect(screen.getByText(/当前能否答复未知/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '重新核对' }));
    expect(await screen.findByText('决定已记录')).toBeTruthy();
    expect(screen.getByText(/原生投递与执行情况未知/)).toBeTruthy();
    expect(screen.getByText('#10')).toBeTruthy();
    expect(screen.getAllByRole('button')).toHaveLength(1);
    expect(read).toHaveBeenCalledTimes(2);
    for (const [path] of read.mock.calls) expect(path).toBe('/audit/command-reviews/' + id);
    view.rerender(<CommandReviewAudit id={id} client={client} stale />);
    expect(screen.queryByText('决定已记录')).toBeNull();
    expect(screen.getByText(/暂时无法核对/)).toBeTruthy();
    expect(read).toHaveBeenCalledTimes(2);
    expect(write).not.toHaveBeenCalled();
  });

  it('reconciles the exact request on manual refresh or a new matching receipt, not unrelated polling', async () => {
    const client = new ApiClient('');
    const read = vi.spyOn(client, 'read').mockResolvedValueOnce([request]).mockResolvedValueOnce([request])
      .mockResolvedValueOnce([request, decision]);
    const page = (events: Event[], refreshVersion: number) =>
      <AuditPage snapshot={{ project: null, events }} client={client} focusId={id} stale={false} refreshVersion={refreshVersion} />;
    const view = render(page([request], 0));
    expect(await screen.findByText('仅查到请求记录')).toBeTruthy();
    view.rerender(page([{ ...decision, object_id: other }, request], 0));
    expect(read).toHaveBeenCalledTimes(1);
    view.rerender(page([request], 1));
    expect(await screen.findByText('仅查到请求记录')).toBeTruthy();
    expect(read).toHaveBeenCalledTimes(2);
    view.rerender(page([decision, request], 1));
    expect(await screen.findByText('决定已记录')).toBeTruthy();
    expect(read).toHaveBeenCalledTimes(3);
  });

  it('discards late reads from another selection and isolates expired requests', async () => {
    const client = new ApiClient('');
    let resolve!: (value: Event[]) => void;
    const earlier = new Promise<Event[]>((done) => { resolve = done; });
    const read = vi.spyOn(client, 'read').mockReturnValueOnce(earlier)
      .mockResolvedValueOnce([request, expired].map((event) => ({ ...event, object_id: other })));
    const view = render(<CommandReviewAudit id={id} client={client} stale={false} />);
    view.rerender(<CommandReviewAudit id={other} client={client} stale={false} />);
    expect(await screen.findByText('请求已过期')).toBeTruthy();
    await act(async () => { resolve([request, decision]); await earlier; });
    expect(read.mock.calls[0][1]?.aborted).toBe(true);
    expect(screen.queryByText('决定已记录')).toBeNull();
    expect(screen.getByText('请求已过期')).toBeTruthy();
    expect(screen.queryByText(id)).toBeNull();
  });

  it.each([
    [decision], [request, { ...decision, object_id: other }], [request, { ...decision, actor: 'other' }],
    [request, { ...decision, sequence: 7 }], [request, decision, expired], [request, { ...decision, detail: 'ignored' }],
  ].map((events) => ({ events })))('withholds inconsistent or ambiguous records %#', async ({ events }) => {
    const client = new ApiClient('');
    vi.spyOn(client, 'read').mockResolvedValue(events);
    render(<CommandReviewAudit id={id} client={client} stale={false} />);
    expect(await screen.findByText(/没有可核对的原请求记录/)).toBeTruthy();
    expect(screen.queryByText('决定已记录')).toBeNull();
  });

  it('does not fetch an invalid ID or interpret an unavailable lookup as a decision', async () => {
    const client = new ApiClient('');
    const read = vi.spyOn(client, 'read').mockRejectedValue(new ApiError('network_error', 'offline'));
    const view = render(<CommandReviewAudit id="review_wrong" client={client} stale={false} />);
    expect(read).not.toHaveBeenCalled();
    view.rerender(<CommandReviewAudit id={id} client={client} stale={false} />);
    expect(await screen.findByText(/暂时无法核对/)).toBeTruthy();
    expect(read).toHaveBeenCalledTimes(1);
    expect(screen.queryByText('决定已记录')).toBeNull();
  });
});
