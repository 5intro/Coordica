import { fireEvent, render, screen, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { DSHResumeAuthorization } from '../api.generated';
import { ApiClient, ApiError } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { localRun, localTask, nodeSnapshot } from '../test/nodeSnapshot';
import { DSHResume } from './DSHResume';
import { Tasks } from './Tasks';

const task = { ...localTask, version: 7, hold_reason: 'human_decision', current_run_id: '' };
const run = { ...localRun, state: 'stopped', version: 3, quiescent: true };
const path = `/dsh-resume-authorizations/${run.id}`;
const verified: DSHResumeAuthorization = { id: 'authorization_1', task_id: task.id, state: 'evidence_verified', evidence: {
  link_revision: 2, native_session_digest: 'native', local_proof_digest: 'proof', scope: {
    run_id: run.id, node_id: run.node_id, run_generation: run.generation, task_version: task.version, run_version: run.version,
    binding_id: 'session_1', binding_version: 6, binding_generation: 1,
  },
} };

it('authorizes the exact verified evidence once and keeps regular recovery separate', async () => {
  const client = new ApiClient('owner');
  const read = vi.spyOn(client, 'read').mockResolvedValueOnce(verified).mockResolvedValueOnce({ ...verified, state: 'authorized' });
  const write = vi.spyOn(client, 'write').mockResolvedValue({ ...verified, state: 'authorized' });
  const state = { ...centerSnapshot, tasks: [task], runs: [run], nodes: [nodeSnapshot.node] };
  render(<Tasks client={client} refresh={vi.fn()} initialId={task.id} snapshot={state} />);
  expect(screen.getByRole('button', { name: '恢复执行（新 Run）' })).toBeTruthy();
  const panel = screen.getByRole('region', { name: '续接原 DSH 会话' });
  expect(within(panel).getByText(/Windows-dsh/)).toBeTruthy();
  const authorize = await within(panel).findByRole('button', { name: '授权一次原会话续接' });
  fireEvent.click(authorize);
  fireEvent.click(authorize);
  await within(panel).findByText('已授权，等待原 Runner 执行');
  expect(read).toHaveBeenCalledWith(path, expect.any(AbortSignal));
  expect(write).toHaveBeenCalledExactlyOnceWith(`${path}/authorize`, { evidence_id: verified.id, expected_link_revision: 2 });
  expect(within(panel).queryByRole('button', { name: '授权一次原会话续接' })).toBeNull();
  expect(within(panel).queryByRole('button', { name: /^续接原 DSH 会话$/ })).toBeNull();
});

it.each([
  ['claim_recorded', undefined, '已记录领取，未发送续接请求'],
  ['resume_pending', undefined, '已领取，续接结果待确认'],
  ['resume_not_sent', { state: 'resume_not_sent' }, '未发送续接请求'],
  ['resume_confirmed', { state: 'resume_confirmed', command_id: 'resume_1', release_id: 'release_1' }, '续接已确认，进程已关闭'],
  ['resume_unknown', { state: 'resume_unknown', command_id: 'resume_1' }, '续接结果未知'],
] as const)('shows the authoritative %s receipt and no activation control', async (state, result, copy) => {
  const client = new ApiClient('owner');
  vi.spyOn(client, 'read').mockResolvedValue({ ...verified, state, result });
  render(<DSHResume task={task} run={run} client={client} />);
  await screen.findByText(copy);
  expect(screen.getAllByRole('button').map((button) => button.textContent)).toEqual(['刷新续接记录']);
});

it('distinguishes missing, stale and foreign evidence when refreshing', async () => {
  const client = new ApiClient('owner');
  const read = vi.spyOn(client, 'read')
    .mockRejectedValueOnce(new ApiError('not_found', '对象不存在', 404))
    .mockRejectedValueOnce(new ApiError('version_conflict', '映射版本已变化', 409))
    .mockResolvedValueOnce({ ...verified, evidence: { ...verified.evidence, scope: { ...verified.evidence.scope, node_id: 'another-node' } } });
  render(<DSHResume task={task} run={run} client={client} />);
  await screen.findByText(/待核验/);
  fireEvent.click(screen.getByRole('button', { name: '刷新续接记录' }));
  expect((await screen.findByRole('alert')).textContent).toContain('映射版本已变化');
  fireEvent.click(screen.getByRole('button', { name: '刷新续接记录' }));
  expect((await screen.findByRole('alert')).textContent).toContain('与当前任务或原 Run 不一致');
  expect(screen.queryByRole('button', { name: '授权一次原会话续接' })).toBeNull();
  expect(read).toHaveBeenCalledTimes(3);
});

it('blocks authorization before any read when the original process did not stop', () => {
  const client = new ApiClient('owner');
  const read = vi.spyOn(client, 'read');
  render(<DSHResume task={task} run={{ ...run, state: 'lost', quiescent: false }} client={client} />);
  expect(screen.getByRole('status').textContent).toContain('原运行未确认停止');
  expect(screen.queryByRole('button')).toBeNull();
  expect(read).not.toHaveBeenCalled();
});

it('requests a queued resume only from explicit activation on the opted-in original Runner', async () => {
  const client = new ApiClient('owner');
  const authorized = { ...verified, state: 'authorized' };
  const requested = { ...verified, state: 'resume_requested', workbench: true };
  vi.spyOn(client, 'read').mockResolvedValueOnce(authorized).mockResolvedValueOnce(requested);
  const write = vi.spyOn(client, 'write').mockResolvedValue(requested);
  const node = { ...nodeSnapshot.node, capabilities: nodeSnapshot.node.capabilities?.map((cap) => ({ ...cap, dsh_workbench_resume: true })) ?? [] };
  render(<Tasks client={client} refresh={vi.fn()} initialId={task.id} snapshot={{ ...centerSnapshot, tasks: [task], runs: [run], nodes: [node] }} />);
  const active = await screen.findByRole('button', { name: '在原 Runner 续接' });
  expect(write).not.toHaveBeenCalled();
  expect(screen.queryByText('原 Runner 终端命令')).toBeNull();
  fireEvent.click(active);
  fireEvent.click(active);
  await screen.findByText('已请求，等待原 Runner 领取');
  expect(write).toHaveBeenCalledExactlyOnceWith(`${path}/request-execution`, { evidence_id: verified.id, expected_link_revision: 2 });
  expect(screen.queryByRole('button', { name: '在原 Runner 续接' })).toBeNull();
});

it('opens the second-input confirmation only for an unconsumed opt-in resume', async () => {
  const client = new ApiClient('owner');
  vi.spyOn(client, 'read').mockResolvedValue({ ...verified, state: 'authorized' });
  const write = vi.spyOn(client, 'write');
  const view = render(<DSHResume task={task} run={run} client={client} />);
  await screen.findByText('已授权，等待原 Runner 执行');
  expect(screen.queryByRole('textbox', { name: '第二问正文' })).toBeNull();
  view.rerender(<DSHResume task={task} run={run} client={client} workbenchResume />);
  const input = await screen.findByRole('textbox', { name: '第二问正文' });
  fireEvent.change(input, { target: { value: 'specific second input' } });
  expect(write).not.toHaveBeenCalled();
  expect(screen.queryByRole('button', { name: '让原 Runner 在一分钟内登记摘要（不发送）' })).toBeNull();
  view.rerender(<DSHResume task={task} run={run} client={client} workbenchResume prepareFollowup />);
  expect(screen.getByRole('button', { name: '让原 Runner 在一分钟内登记摘要（不发送）' })).toBeTruthy();
  expect(screen.getByRole('button', { name: '确认这段第二问（仅交付，不发送）' })).toBeTruthy();
});

it('shows a consumed handoff after a fresh read without offering to send again', async () => {
  const client = new ApiClient('owner');
  vi.spyOn(client, 'read').mockResolvedValue({ ...verified, state: 'authorized', followup: {
    id: 'input-receipt', state: 'input_claimed_no_send', input_sha256: 'f'.repeat(64),
  } });
  const write = vi.spyOn(client, 'write');
  render(<DSHResume task={task} run={run} client={client} workbenchResume />);
  const panel = await screen.findByRole('region', { name: '同会话第二问' });
  expect(within(panel).getByText('Center 已记录领取，未发送至 DSH')).toBeTruthy();
  expect(within(panel).getByText('f'.repeat(64))).toBeTruthy();
  expect(within(panel).queryByRole('button')).toBeNull();
  expect(write).not.toHaveBeenCalled();
});

it('takes and releases resources only for the displayed preparation after separate Owner actions', async () => {
  const client = new ApiClient('owner');
  const followup = { id: 'prepared-input', state: 'prepared_no_send', input_sha256: 'f'.repeat(64), expires_at_ms: Date.now() + 60000 };
  const prepared = { ...verified, state: 'authorized', followup };
  const hold = { id: 'one-hold', state: 'reserved_no_send', seconds: 8, until_ms: Date.now() + 8000 };
  const reserved = { ...prepared, followup: { ...followup, resource_hold: hold } };
  const released = { ...prepared, followup: { ...followup, resource_hold: { ...hold, state: 'released_unsent' } } };
  vi.spyOn(client, 'read').mockResolvedValueOnce(prepared).mockResolvedValueOnce(reserved).mockResolvedValueOnce(released);
  const write = vi.spyOn(client, 'write').mockResolvedValueOnce(reserved).mockResolvedValueOnce(released);
  render(<DSHResume task={task} run={run} client={client} workbenchResume prepareFollowup />);
  const field = await screen.findByRole('spinbutton', { name: '预留秒数（1–60）' });
  expect(write).not.toHaveBeenCalled();
  fireEvent.change(field, { target: { value: '8' } });
  fireEvent.click(screen.getByRole('button', { name: '预留第二问资源（不发送）' }));
  const release = await screen.findByRole('button', { name: '释放预留资源' });
  expect(screen.queryByRole('button', { name: '在原 Runner 续接' })).toBeNull();
  expect(write).toHaveBeenNthCalledWith(1, path + '/reserve-followup', { confirmation_id: followup.id, input_sha256: followup.input_sha256, seconds: 8 });
  fireEvent.click(release);
  await screen.findByText(/已手动释放，未发送/);
  expect(write).toHaveBeenNthCalledWith(2, path + '/release-followup', { confirmation_id: followup.id, hold_id: hold.id });
  expect(screen.queryByRole('button', { name: '预留第二问资源（不发送）' })).toBeNull();
});

it('requires the native send capability and reads an uncertain delivery without offering a retry', async () => {
  const client = new ApiClient('owner');
  const hold = { id: 'hold', state: 'reserved_no_send', seconds: 8, until_ms: Date.now() + 8000 };
  const followup = { id: 'input', state: 'prepared_no_send', input_sha256: 'a'.repeat(64), resource_hold: hold };
  const read = vi.spyOn(client, 'read').mockResolvedValue({ ...verified, state: 'authorized', followup });
  const write = vi.spyOn(client, 'write');
  const view = render(<DSHResume task={task} run={run} client={client} workbenchResume prepareFollowup />);
  await screen.findByRole('button', { name: '释放预留资源' });
  const name = '确认在原会话发送一次';
  expect(screen.queryByRole('button', { name })).toBeNull();
  view.rerender(<DSHResume task={task} run={run} client={client} workbenchResume prepareFollowup sendFollowup />);
  expect(screen.getByRole('button', { name }).hasAttribute('disabled')).toBe(true);
  read.mockResolvedValue({ ...verified, state: 'resume_unknown', result: { state: 'resume_unknown' }, followup: {
    ...followup, resource_hold: { ...hold, state: 'reserved_dispatch_possible' }, dispatch: { state: 'outcome_unknown' },
  } });
  fireEvent.click(screen.getByRole('button', { name: '刷新续接记录' }));
  await screen.findByText(/第二问结果未知，资源保留待核对/);
  fireEvent.click(screen.getByText('在原 Runner 只读核对回执'));
  expect(screen.getByText(/assignment-resume --paired-runner-data/).textContent).toContain('--run ' + run.id + ' --status');
  expect(screen.queryByRole('button', { name })).toBeNull();
  expect(write).not.toHaveBeenCalled();
});
