import type { Candidate, Snapshot, Task } from '../api.generated';
import { time } from '../components/ui';

// Additive projection. Do not infer new publication authority from a wait
// record, an absent next-retry timestamp, or an old candidate's receipt.
export interface IntegrationHoldProjection {
  candidate_id: string;
  candidate_version: number;
  commit: string;
  stage: string;
  code: string;
  message: string;
  last_attempt: string;
  retry_at: string;
  failures: number;
  shared_repository?: boolean;
  intent_id?: string;
  blocking_candidate_id?: string;
  dependency_task_id?: string;
  publication?: {
    expected_commit: string;
    desired_commit: string;
    observed_commit?: string;
    observed_at?: string;
    last_reconcile_at?: string;
    reconcile_attempts: number;
    push_attempts?: number;
  };
}
type HeldCandidate = Candidate & { integration_hold?: IntegrationHoldProjection | null };

export function integrationHold(candidate?: Candidate): IntegrationHoldProjection | undefined {
  return (candidate as HeldCandidate | undefined)?.integration_hold ?? undefined;
}
export function integrationHoldCurrent(candidate: Candidate, hold: IntegrationHoldProjection): boolean {
  return hold.candidate_id === candidate.id && hold.candidate_version === candidate.version && hold.commit === candidate.commit;
}
export function unknownPublication(candidate?: Candidate): boolean {
  return integrationHold(candidate)?.stage === 'remote_write_unknown';
}
export function taskHeldCandidate(snapshot: Snapshot, task: Task): Candidate | undefined {
  if (!task.current_candidate_id) return;
  return snapshot.candidates?.find(c=>c.id===task.current_candidate_id && c.task_id===task.id && integrationHold(c));
}

export function integrationStageLabel(stage: string) {
  switch(stage){
    case 'prepare': return '固定候选准备等待';
    case 'validate': return '固定候选验证等待';
    case 'pre_intent_query': return '落地主线读取失败';
    case 'pre_intent_gate': return '落地前置门禁等待';
    case 'remote_write_unknown': return '远端写入结果未知';
    case 'remote_write_rejected': return '远端明确拒绝发布';
    default: return '集成阶段待核对';
  }
}

// Use finite labels rather than rendering opaque transport stderr, local paths,
// URLs or tokens. Unrecognized codes intentionally do not reveal their contents.
export function integrationReasonLabel(code: string): string {
  switch(code){
    case 'tls': return 'Git TLS 证书验证失败；核对系统时间、受信证书及代理，不关闭证书校验。';
    case 'git_auth': return 'Git 非交互认证失败；核对实际执行主机的仓库授权和本机凭据。';
    case 'proxy': return 'Git 代理不可用或需要认证；核对 Git 专用代理。';
    case 'network': return 'Git 网络连接失败；核对网络与 Git 专用代理。';
    case 'network_timeout': return 'Git 仓库访问超时；核对专用代理和仓库连接。';
    case 'git_repository': return 'Git 仓库访问失败；核对仓库地址、目标分支和非交互授权。';
    case 'publication_barrier': return '另一发布意图的远端结果尚未核对；当前候选未发起新写入，保持单一落地执行者。';
    case 'publication_dependency': return '显式前置任务尚未集成或验证；不能将待发布代码当作已集成依赖。';
    case 'push_not_launched': return 'Git 本次推送尚未启动；重新核对主线和门禁后才能发布。';
    case 'lease_rejected': return 'Git 明确拒绝当前租约，未应用本次写入；先核对最新主线和门禁。';
    case 'remote_rejected': return 'Git 远端明确拒绝确切目标引用，未应用本次写入；先核对仓库规则和门禁。';
    case 'unconfirmed_remote': return '既有远端写入尚无确切结果；按原发布意图核对实际版本，不直接重发。';
    case 'operational_failure': return '集成操作未完成；中心将核对已有记录和原候选后再继续。';
    case 'waiting_gate': return '当前前置条件尚未满足，等待中心按原授权核对。';
    case 'protected_approval': return '受保护候选需要确切的原 C 批准；不自动扩大授权。';
    case 'blocking_tests': return '程序门禁尚未通过；不把旧检查当作当前候选通过证据。';
    case 'authorization_changed': return '当前授权已变化，需核对原任务；不得直接发布。';
    case 'rules_changed': return '评审或集成规则已变化，需核对原固定候选。';
    case 'version_conflict': return '任务或候选版本已变化，需重新核对版本。';
    case 'conflict': return '当前记录或发布条件冲突，需核对原候选及已有回执。';
    case 'publication_gate': return '发布前置条件尚未满足；中心将按原固定候选和授权重新核对。';
    case 'publication_pending': return '发布尚未满足门禁；等待既有中心流程重新核对。';
    case 'remote_write_unknown': return '远端写入尚无确切结果，需按既有发布意图对账。';
    case 'reconcile_pending': return '原发布意图尚未完成对账；保留固定候选与版本证据。';
    case 'repository_unavailable': return '共享仓库读取暂不可用。';
    default: return '中心记录了等待原因，当前页面尚不能识别其类别；保留原状态并刷新核对。';
  }
}

export function integrationHoldSummary(candidate?: Candidate): string {
  const hold = integrationHold(candidate);
  if (!candidate || !hold) return '';
  return integrationHoldCurrent(candidate, hold)
    ? `${integrationStageLabel(hold.stage)} · 下一次重试/对账 ${time(hold.retry_at)}`
    : '集成等待记录版本待核对';
}
