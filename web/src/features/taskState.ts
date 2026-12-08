import type { Node, Run, Task } from '../api.generated';

// Verification completes without creating or integrating a code candidate.
export const completedTask = (state: string) => ['integrated', 'verified'].includes(state);
export const terminalTask = (state: string) => completedTask(state) || state === 'cancelled';

export const awaitingFirstClaim = (task: Task) => task.state === 'ready' && task.approved_version > 0 &&
  task.generation === 0 && !task.current_run_id && !task.current_candidate_id;

export function firstClaimLabel(task: Task, nodes: readonly Node[] | null): string {
  const id = task.codex_pilot_node_id;
  if (task.hold_reason || task.tool !== 'codex' || !id) return '已批准，尚未领取';
  const name = nodes?.find((node) => node.id === id)?.name || id;
  return `等待指定节点 ${name} 领取`;
}

// After a stopped pilot releases current_run_id, its claim generation still identifies the assignment.
// An absent or ambiguous receipt cannot establish the state of its process.
export function taskExecutionState(task: Task, runs: readonly Run[]): string | undefined {
  if (task.state !== 'executing' || task.tool !== 'codex' || !task.codex_pilot_node_id || task.current_candidate_id) return task.state;
  if (task.generation <= 0 || task.authorization_version <= 0) return;
  const matches = runs.filter((run) => run.task_id === task.id && run.generation === task.generation
    && run.kind === 'implement' && run.tool === task.tool && run.node_id === task.codex_pilot_node_id
    && run.authorization_version === task.authorization_version && run.goal_authorization_version === task.goal_authorization_version
    && run.goal_version === task.goal_version && run.baseline_version === task.baseline_version && run.baseline_digest === task.baseline_digest
    && (!task.current_run_id || run.id === task.current_run_id));
  if (matches.length !== 1) return;
  const [run] = matches;
  if (run.quiescent) {
    if (run.state === 'stopped' || run.state === 'failed') return run.state;
    return;
  }
  if (task.current_run_id !== run.id) return;
  if (run.state === 'running') return 'executing';
  if (run.state === 'lost' || run.state === 'cancel_requested') return run.state;
}

// The Task view retains the workflow stage when its execution evidence is incomplete.
export function taskDisplayState(task: Task, runs: readonly Run[] = []): string {
  return taskExecutionState(task, runs) ?? task.state;
}
