import { describe, expect, it } from 'vitest';
import { localRun, localTask } from '../test/nodeSnapshot';
import { taskDisplayState } from './taskState';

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
