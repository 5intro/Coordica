import type { Run, Task } from '../api.generated';

// Verification completes without creating or integrating a code candidate.
export const completedTask = (state: string) => ['integrated', 'verified'].includes(state);
export const terminalTask = (state: string) => completedTask(state) || state === 'cancelled';

// A claimed pilot task retains its development stage while held for a decision.
// Project its execution status from the persisted Run for that assignment.
export function taskDisplayState(task: Task, runs: readonly Run[] = []): string {
  if (task.state !== 'executing' || !task.codex_pilot_node_id || task.current_candidate_id) return task.state;
  const run = runs.find((item) => item.task_id === task.id && item.generation === task.generation
    && item.kind === 'implement' && item.tool === 'codex' && item.node_id === task.codex_pilot_node_id
    && (!task.current_run_id || item.id === task.current_run_id));
  if (run?.state === 'stopped' && run.quiescent) return 'stopped';
  if (task.current_run_id && run && !run.quiescent && (run.state === 'lost' || run.state === 'cancel_requested')) {
    return run.state;
  }
  return task.state;
}
