import { technicalDeliveryHold, deliveryLabel } from './DeliveryOutcome';
import type { NodeSnapshot, Run, Task } from '../api.generated';
import { ApiError } from '../api/client';
import { reasonLabel, runStatus, stateLabel } from '../components/ui';
import { awaitingFirstClaimInSnapshot, currentTaskRun, observedRunState, taskDisplayState } from './taskState';
import { dispatchWaitLabel } from './WorkShares';
import { currentWork } from './management';

export function accessDenied(cause: unknown) {
  return cause instanceof ApiError && (cause.status === 401 || cause.status === 403 ||
    cause.code === 'unauthorized' || cause.code === 'forbidden');
}

export function discardRunnerSnapshot(cause: unknown) {
  return accessDenied(cause) || cause instanceof ApiError &&
    ['incompatible_response', 'invalid_response', 'invalid_center_response'].includes(cause.code);
}

export const needsStopReceipt = (run: Run) => !run.quiescent &&
  (!currentWork(run) || run.state === 'lost' || run.state === 'cancel_requested');

export function taskWait(task: Task) {
  return [...new Set([task.hold_reason, task.requirement_hold_reason].filter(Boolean).map(reason => reasonLabel(reason!))),
    dispatchWaitLabel(task.dispatch_wait_reason)].filter(Boolean).join(' · ');
}

export function boundQueue(snapshot: NodeSnapshot) {
  const assigned = new Set(snapshot.assigned_task_ids);
  return (snapshot.tasks ?? []).filter(task => assigned.has(task.id) && snapshot.runs?.some(run => run.node_id === snapshot.node.id && run.task_id === task.id) && !task.verification &&
    awaitingFirstClaimInSnapshot(task, snapshot.runs));
}

export function runnerTaskStatus(task: Task, snapshot: NodeSnapshot, stale: boolean) {
  if (stale) return '上次记录 · 状态待核对';
  if (snapshot.historical_task_ids?.includes(task.id)) return '本机历史 · ' + stateLabel(task.state);
  const outcome = deliveryLabel(task);
  const wait = taskWait(task);
  if (wait) return outcome ? `${outcome} · ${wait}` : wait;
  if (task.state === 'executing') {
    const run = currentTaskRun(task, snapshot.runs);
    if (!run) return '当前执行待核对';
    if (!run.quiescent) return runStatus(observedRunState(run));
    return run.state === 'lost' ? '失联 · 已确认静止' : stateLabel(run.state);
  }
  if (task.state === 'ready') {
    if (snapshot.project_paused) return '等待 Owner 恢复项目';
    if (snapshot.node.draining || snapshot.node.disabled_new_work) return '本机暂停领取';
    if (snapshot.assigned_task_ids?.includes(task.id) && !task.verification && awaitingFirstClaimInSnapshot(task, snapshot.runs)) {
      return '已绑定 · 待领取';
    }
    return '等待中心派发';
  }
  return stateLabel(taskDisplayState(task, snapshot.runs ?? []));
}

export const runnerHumanDecision = (task: Task) => !technicalDeliveryHold(task) && ["human_decision","budget","check_configuration","scope"].includes(task.hold_reason);
