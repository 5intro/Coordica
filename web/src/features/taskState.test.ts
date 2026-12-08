import { describe, expect, it } from 'vitest';
import { localRun, localTask } from '../test/nodeSnapshot';
import { taskDisplayState, taskExecutionState } from './taskState';

const task = { ...localTask, tool: 'codex', codex_pilot_node_id: localRun.node_id };
const run = { ...localRun, tool: 'codex' };
const stoppedRun = { ...run, state: 'stopped', quiescent: true };

describe('opt-in Codex task execution status', () => {
  it.each([
    { current_run_id: '', hold_reason: 'human_decision' },
    { current_run_id: '', hold_reason: 'paused' },
    { current_run_id: run.id, hold_reason: 'offline' },
  ])('shows a confirmed stop even when the current run was cleared (%#)', (fields) => {
    expect(taskDisplayState({ ...task, ...fields }, [stoppedRun])).toBe('stopped');
  });

  it('distinguishes cancellation in progress, lost execution and missing stop proof', () => {
    expect(taskDisplayState({ ...task, hold_reason: 'paused' }, [{ ...run, state: 'cancel_requested' }]))
      .toBe('cancel_requested');
    expect(taskDisplayState({ ...task, hold_reason: 'offline' }, [{ ...run, state: 'lost' }])).toBe('lost');
    expect(taskDisplayState(task, [{ ...stoppedRun, quiescent: false }])).toBe('executing');
    expect(taskDisplayState({ ...task, hold_reason: 'paused' }, [run])).toBe('executing');
    expect(taskDisplayState({ ...task, hold_reason: 'offline' })).toBe('executing');
  });

  it.each([
    { task_id: 'different-task' },
    { generation: run.generation - 1 },
    { node_id: 'unassigned-node' },
    { kind: 'review' },
    { tool: 'dsh' },
    { id: 'different-run' },
  ])('ignores stop evidence for a different assignment (%#)', (fields) => {
    expect(taskDisplayState(task, [{ ...stoppedRun, ...fields }])).toBe('executing');
  });

  it('keeps existing lifecycle states when the work has moved on or routing was not pinned', () => {
    expect(taskDisplayState(localTask, [stoppedRun])).toBe('executing');
    expect(taskDisplayState({ ...task, state: 'ready' }, [stoppedRun])).toBe('ready');
    expect(taskDisplayState({ ...task, state: 'cancelled' }, [stoppedRun])).toBe('cancelled');
    expect(taskDisplayState({ ...task, state: 'awaiting_integration', current_candidate_id: 'candidate' }, [stoppedRun]))
      .toBe('awaiting_integration');
  });
});


describe('assignment evidence for a linked pilot task', () => {
  const released = { ...task, current_run_id: '', hold_reason: 'human_decision' };
  it.each([
    { task_id: 'other-task' }, { generation: 0 }, { node_id: 'other-node' }, { tool: 'dsh' }, { kind: 'review' },
    { authorization_version: 2 }, { goal_authorization_version: 2 }, { goal_version: 2 },
    { baseline_version: 2 }, { baseline_digest: 'other' },
  ])('ignores a stopped receipt from a different assignment (%#)', (change) => {
    expect(taskExecutionState(released, [{ ...stoppedRun, ...change }])).toBeUndefined();
  });

  it('requires the exact current ID or a single matching released assignment', () => {
    const other = { ...stoppedRun, id: 'other' };
    expect(taskExecutionState(task, [other])).toBeUndefined();
    expect(taskExecutionState(task, [other, run])).toBe('executing');
    expect(taskExecutionState(released, [other, stoppedRun])).toBeUndefined();
    expect(taskExecutionState(released, [run])).toBeUndefined();
  });

  it('separates a lost, failed or incomplete run from a confirmed stop', () => {
    expect(taskExecutionState(task, [{ ...run, state: 'lost' }])).toBe('lost');
    expect(taskExecutionState(task, [{ ...run, state: 'stopped' }])).toBeUndefined();
    expect(taskExecutionState(released, [{ ...stoppedRun, state: 'failed' }])).toBe('failed');
    expect(taskExecutionState(released, [{ ...stoppedRun, state: 'succeeded' }])).toBeUndefined();
  });
});

describe('paused ordinary Claude implementation', () => {
  const paused = { ...localTask, tool: 'claude', hold_reason: 'paused' };
  const claudeRun = { ...localRun, tool: 'claude' };
  const stopped = { ...claudeRun, state: 'stopped', quiescent: true };
  const released = { ...paused, current_run_id: '' };

  it('shows a pending stop or a disconnected Run without claiming its process stopped', () => {
    expect(taskDisplayState(paused, [{ ...claudeRun, state: 'cancel_requested' }])).toBe('cancel_requested');
    expect(taskDisplayState(paused, [{ ...claudeRun, state: 'lost' }])).toBe('lost');
    expect(taskDisplayState(paused, [{ ...stopped, quiescent: false }])).toBe('execution_unknown');
    expect(taskDisplayState(paused)).toBe('execution_unknown');
  });

  it('retains confirmed stop on readback after the task releases its current Run', () => {
    expect(taskDisplayState(paused, [stopped])).toBe('stopped');
    expect(taskDisplayState(released, [stopped])).toBe('stopped');
    expect(taskDisplayState(released, [stopped, { ...stopped, id: 'ambiguous-run' }])).toBe('execution_unknown');
    expect(taskDisplayState(paused, [{ ...stopped, id: 'wrong-current-run' }])).toBe('execution_unknown');
  });

  it.each([
    { task_id: 'another-task' }, { generation: 0 }, { tool: 'codex' }, { kind: 'review' },
    { node_id: 'center' }, { node_id: '' }, { authorization_version: 2 },
    { goal_authorization_version: 2 }, { baseline_digest: 'another-baseline' },
    { state: 'succeeded' }, { state: 'failed' },
  ])('keeps stale or different execution evidence unknown (%#)', (change) => {
    expect(taskDisplayState(released, [{ ...stopped, ...change }])).toBe('execution_unknown');
  });

  it('keeps the normal task stage outside an Owner pause', () => {
    expect(taskDisplayState({ ...paused, hold_reason: '' }, [stopped])).toBe('executing');
    expect(taskDisplayState({ ...paused, tool: 'dsh' }, [stopped])).toBe('executing');
    expect(taskDisplayState({ ...paused, state: 'ready' }, [stopped])).toBe('ready');
  });
});
