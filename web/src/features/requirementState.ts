import type { Requirement, Task } from '../api.generated';
import { terminalTask } from './taskState';

export function requirementTasks(requirement: Requirement, tasks: Task[]) {
  const current: Task[] = [];
  const historical: Task[] = [];
  const revision = requirement.content_revision ?? 1;
  for (const task of tasks) {
    if (!task.requirement_ids?.includes(requirement.id)) continue;
    const pinned = task.requirement_revisions?.[requirement.id] ?? 1;
    if (pinned === revision) current.push(task);
    else historical.push(task);
  }
  return { current, historical };
}

export function activeRequirement(requirement: Requirement, tasks: Task[]) {
  if (requirement.state === 'withdrawn') return false;
  const { current } = requirementTasks(requirement, tasks);
  return !current.length || current.some((task) => !terminalTask(task.state));
}
