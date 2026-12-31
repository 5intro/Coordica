import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ApiClient } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { readyInitialization } from '../test/initialization';
import { ProjectInitialization } from './ProjectInitialization';

it('exposes the old analyzed grant and sends a new explicit timeout for the original settled operation', async () => {
  const client = new ApiClient('owner');
  const write = vi.spyOn(client, 'write').mockResolvedValue({});
  const current = { ...readyInitialization, status: 'draft', operation_state: 'failed', operation_timeout_seconds: 300, operation_timed_out: true, result: null };
  render(<ProjectInitialization snapshot={{ ...centerSnapshot, project: { ...centerSnapshot.project!, paused: true }, initialization: current }} client={client} refresh={vi.fn()} />);
  expect(screen.getByText('本轮实际时限：300 秒')).toBeTruthy();
  const button = screen.getByRole('button', { name: '调整时限并重新分析' });
  expect(button).toHaveProperty('disabled', true);
  fireEvent.change(screen.getByRole('spinbutton', { name: /本次分析时限/ }), { target: { value: '720' } });
  fireEvent.click(button);
  await waitFor(() => expect(write).toHaveBeenCalledWith('/initialization/analyze', {
    expected_version: current.version, kind: current.kind, retry_operation_id: current.operation_id, timeout_seconds: 720,
  }));
});
