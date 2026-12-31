import type { Task } from '../api.generated';
import { time } from '../components/ui';
import type { TaskApprovalSettings } from './LeaderTaskApprovalSettings';

type LeaderApprovalReceipt = {
  planning_run_id: string; planning_generation: number; automation_version: number;
  task_version: number; authorization_version: number; baseline_version: number;
  baseline_digest: string; goal_version: number; goal_authorization_version: number;
  reason: string; approved_at: string; evaluated_draft?: boolean;
};

function validReceipt(value: unknown): value is LeaderApprovalReceipt {
  if (!value || typeof value !== 'object') return false;
  const receipt = value as Partial<LeaderApprovalReceipt>;
  return typeof receipt.planning_run_id === 'string' && receipt.planning_run_id.length > 0 &&
    typeof receipt.approved_at === 'string' && !Number.isNaN(Date.parse(receipt.approved_at)) &&
    typeof receipt.baseline_digest === 'string' &&
    [receipt.planning_generation, receipt.automation_version, receipt.task_version, receipt.authorization_version,
      receipt.baseline_version, receipt.goal_version, receipt.goal_authorization_version].every(
      version => Number.isSafeInteger(version) && Number(version) > 0);
}

export function LeaderTaskApprovalEvidence({ task, settings, stale }: {
  task: Task & { leader_approval?: unknown }; settings: TaskApprovalSettings; stale: boolean;
}) {
  const receipt = task.leader_approval;
  if (validReceipt(receipt)) {
    const exact = !stale && task.state !== 'draft' && task.approved_version === receipt.task_version &&
      task.authorization_version === receipt.authorization_version && task.baseline_version === receipt.baseline_version &&
      task.baseline_digest === receipt.baseline_digest && task.goal_version === receipt.goal_version &&
      task.goal_authorization_version === receipt.goal_authorization_version;
    return <section className="detail-section" aria-label="Leader 自动批准回执">
      <h3>Leader 自动批准回执</h3>
      {receipt.evaluated_draft === true && <p>依据：对已有草稿精确版本的结构化评估。</p>}
      <p>{exact ? '中心记录 Leader 已自动批准此契约版本。' :
        '历史批准回执；不作为当前契约已批准或可派发的证明。'}</p>
      <p>{time(receipt.approved_at)} · 契约 v{receipt.task_version} · 授权 v{receipt.authorization_version}</p>
      <p>批准不等于已执行、已通过测试或已取得 GitHub 审批。</p>
      <details><summary>核对批准依据</summary>
        <p>规划运行 <code>{receipt.planning_run_id}</code> · 代次 {receipt.planning_generation} · 系统自动化 v{receipt.automation_version}</p>
        <p>目标 v{receipt.goal_version} / 授权 v{receipt.goal_authorization_version} · 基线 v{receipt.baseline_version}</p>
      </details>
      <a href="#audit">查看批准审计</a>
    </section>;
  }
  if (task.state !== 'draft' || typeof settings.auto_approve_tasks !== 'boolean') return null;
  return <section className="detail-section" aria-label="Leader 批准状态">
    <h3>仍需 Owner 批准</h3>
    <p>{stale ? '当前中心状态未核对。' : !settings.auto_approve_tasks ? 'Leader 自动批准权限关闭。' :
      !settings.enabled ? '系统自动化关闭。' : '未收到此任务的有效 Leader 自动批准回执。中心保留草稿；尚未报告该任务的具体未批准原因。'}</p>
    <p>未核验任务、风险与未知条件、扩大授权及重大决策须人工核对。开启自动批准不会自动批准旧草稿；须由实际后续 Leader 评估，且不会自动恢复调度。</p>
    <a href="#automation">查看系统自动化设置</a>
  </section>;
}
