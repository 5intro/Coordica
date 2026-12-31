import type { RoutingFields } from './TaskRouting';
import type { Node, Run, Task } from '../api.generated';

// Verification completes without creating or integrating a code candidate.
export const completedTask = (state: string) => ['integrated', 'verified'].includes(state);
export const terminalTask = (state: string) => completedTask(state) || state === 'cancelled';

export const awaitingFirstClaim = (task: Task) => task.state === 'ready' && task.approved_version > 0 &&
  task.generation === 0 && !task.current_run_id && !task.current_candidate_id;

type SnapshotRuns = readonly Run[] | null;

export function awaitingFirstClaimInSnapshot(task: Task, runs: SnapshotRuns): boolean {
  return awaitingFirstClaim(task) && Boolean(runs && !runs.some((run) => run.task_id === task.id));
}

function matchesRunAuthorization(task: Task, run: Run): boolean {
  return run.task_id === task.id && run.generation === task.generation
    && run.authorization_version === task.authorization_version && run.goal_authorization_version === task.goal_authorization_version
    && run.goal_version === task.goal_version && run.baseline_version === task.baseline_version && run.baseline_digest === task.baseline_digest;
}

export function currentTaskRun(task: Task, runs: SnapshotRuns): Run | undefined {
  if (!task.current_run_id || task.generation <= 0 || task.authorization_version <= 0) return;
  return runs?.find((run) => run.id === task.current_run_id && matchesRunAuthorization(task, run));
}

export function firstClaimLabel(task: Task & RoutingFields, nodes: readonly Node[] | null): string {
  const directed = task.development_node_id || task.assigned_node_id;
  const id = directed || (task.tool === 'codex' ? task.codex_pilot_node_id : undefined);
  if (task.hold_reason || !id) return '已批准，尚未领取';
  const name = nodes?.find((node) => node.id === id)?.name || id;
  return `等待指定节点 ${name} 领取`;
}

// The Center writes running at claim. Only the Runner's progress report attests activity.
export function observedRunState(run: Run): string {
  if (run.state === 'running' && run.progress?.state !== 'activity_observed') return 'claimed_unconfirmed';
  return run.state;
}

export function activityState(run: Run): string {
  // The Center records its own checks without a Runner claim or progress report.
  return run.node_id === 'center' && run.state === 'running' ? 'center_running' : observedRunState(run);
}

export function runDetailState(run: Run): string {
  return run.node_id && run.node_id !== 'center' ? observedRunState(run) : run.state;
}

export function executionFailureHint(run?: Run) {
  switch (run?.failure_kind) {
    case 'command_denied':
    case 'windows_command_denied':
      return '命令审批或隔离权限被拒。请在原节点核对审批与隔离设置，复检后由 Owner 确认恢复。';
    case 'environment_unready':
      return '执行环境未就绪。请在 Agent 管理核对原节点的隔离与网络配置，复检后由 Owner 确认恢复。';
  }
}

export function failedTaskLaunch(task: Task, runs: readonly Run[]) {
  if (task.hold_reason !== 'human_decision' || task.generation <= 0 || task.current_run_id) return;
  const matches = runs.filter(run => matchesRunAuthorization(task, run) && run.state === 'failed' && run.quiescent &&
    (run.kind === 'review' ? run.candidate_id === task.current_candidate_id && Boolean(run.candidate_id)
      : run.kind === 'implement' && run.tool === task.tool && (!task.development_node_id || task.development_node_id === run.node_id)));
  if (matches.length === 1 && executionFailureHint(matches[0])) return matches[0];
}

// A released Run can explain the task label only when it uniquely matches
// the same assignment generation and authorization.
export function taskExecutionState(task: Task, runs: readonly Run[]): string | undefined {
  if (task.state === 'executing' && failedTaskLaunch(task, runs)) return 'failed';
  const pinned = task.tool === 'codex' ? task.codex_pilot_node_id : undefined;
  const pausedClaude = task.tool === 'claude' && !task.codex_pilot_node_id && task.hold_reason === 'paused';
  if (task.state !== 'executing' || (!pinned && !pausedClaude) || task.current_candidate_id) return task.state;
  const unknown = pausedClaude ? 'execution_unknown' : undefined;
  if (task.generation <= 0 || task.authorization_version <= 0) return unknown;
  const matches = runs.filter((run) => matchesRunAuthorization(task, run)
    && run.kind === 'implement' && run.tool === task.tool
    && (pinned ? run.node_id === pinned : Boolean(run.node_id) && run.node_id !== 'center')
    && (!task.current_run_id || run.id === task.current_run_id));
  if (matches.length !== 1) return unknown;
  const [run] = matches;
  if (run.quiescent) {
    if (run.state === 'stopped' || (pinned && run.state === 'failed')) return run.state;
    return unknown;
  }
  if (task.current_run_id !== run.id) return unknown;
  if (run.state === 'running') return 'executing';
  if (run.state === 'lost' || run.state === 'cancel_requested') return run.state;
  return unknown;
}

// The Task view retains the workflow stage when its execution evidence is incomplete.
export function taskDisplayState(task: Task, runs: readonly Run[] = []): string {
  return taskExecutionState(task, runs) ?? task.state;
}
