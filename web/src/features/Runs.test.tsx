import { fireEvent, render, screen, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ApiClient } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { localRun, localTask, nodeSnapshot } from '../test/nodeSnapshot';
import { Runs } from './Runs';

it('focuses the linked Run disclosure and leaves focus alone when its stop receipt arrives', () => {
  const client = new ApiClient('fixture');
  const write = vi.spyOn(client, 'write');
  const target = { ...localRun, state: 'cancel_requested', quiescent: false };
  const other = { ...localRun, id: 'other-run' };
  const snapshot = { ...centerSnapshot, nodes: [nodeSnapshot.node], tasks: [localTask], runs: [other, target] };
  const props = { client, refresh: vi.fn(), initialId: target.id };
  const view = render(<Runs {...props} snapshot={snapshot} />);
  const table = screen.getByRole('table', { name: '执行活动' });
  const row = within(table).getByRole('row', { current: true });
  const disclosure = within(row).getByText('技术详情');
  expect(document.activeElement).toBe(disclosure);
  expect(within(row).getByText('未确认静止')).toBeTruthy();
  expect(within(row).queryByText('已确认静止')).toBeNull();

  fireEvent.click(disclosure);
  expect(disclosure.closest('details')?.open).toBe(true);
  expect(within(row).getByText(target.id)).toBeTruthy();
  const otherDisclosure = within(table).getAllByText('技术详情').find((item) => item !== disclosure);
  otherDisclosure?.focus();

  view.rerender(<Runs {...props} snapshot={{ ...snapshot, runs: [other, { ...target, state: 'stopped', quiescent: true }] }} />);
  expect(document.activeElement).toBe(otherDisclosure);
  expect(disclosure.closest('details')?.open).toBe(true);
  expect(within(row).getByText('已确认静止')).toBeTruthy();
  expect(within(row).queryByText('未确认静止')).toBeNull();
  expect(write).not.toHaveBeenCalled();
});
