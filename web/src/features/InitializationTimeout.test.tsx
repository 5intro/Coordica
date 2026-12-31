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

it('shows safe failure category, phase, elapsed and next action without treating failure as first-time setup', () => {
 const client=new ApiClient('owner');
 const current={...readyInitialization,status:'draft',operation_state:'failed',operation_failure_code:'approval',operation_failure_stage:'leader',operation_elapsed_seconds:17,operation_attempt:2,operation_max_retries:3,result:null};
 render(<ProjectInitialization snapshot={{...centerSnapshot,project:{...centerSnapshot.project!,paused:true},initialization:current}} client={client} refresh={vi.fn()}/>);
 expect(screen.getByText('分析未完成')).toBeTruthy();
 expect(screen.getByText('读取审批失败')).toBeTruthy();
 expect(screen.getByText(/Leader 分析 · 已用 17 秒 · 重试 1 \/ 3/)).toBeTruthy();
});
