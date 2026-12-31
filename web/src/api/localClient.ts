import type { LocalInfo as ProtocolLocalInfo, NodeSnapshot, Requirement, RequirementProposal } from '../api.generated';
import { ApiClient, ApiError, isWriteReceiptUnconfirmed } from './client';
import { validRunnerAccess } from './workspaceAccess';

export interface LocalDSHCLI {
  override: string;
  resolved_path: string;
  source: string;
  code: string;
  status: 'ready' | 'unavailable' | 'pending';
  can_configure: boolean;
}
function validDSHCLI(value: LocalDSHCLI): boolean {
  return !!value && typeof value.override === 'string' && typeof value.resolved_path === 'string'
    && typeof value.source === 'string' && typeof value.code === 'string'
    && ['ready','unavailable','pending'].includes(value.status) && typeof value.can_configure === 'boolean';
}

export interface LocalInfo extends Omit<ProtocolLocalInfo, 'mode'> {
  mode: 'center' | 'runner';
}

// Match the Center's strings.TrimSpace, including U+0085 but not U+FEFF.
function proposalText(value: string) {
  let start = 0;
  let end = value.length;
  while (start < end && /\p{White_Space}/u.test(value[start])) start++;
  while (end > start && /\p{White_Space}/u.test(value[end - 1])) end--;
  return value.slice(start, end);
}

// The Runner's loopback proxy owns its node credential. Browser requests stay
// on that machine's same-origin page and never obtain an owner or node token.
export class LocalClient {
  private readonly transport = new ApiClient('');

  async info(signal?: AbortSignal): Promise<LocalInfo> {
    let info: LocalInfo;
    try {
      info = await this.transport.read<LocalInfo>('/local/info', signal);
    } catch (error) {
      if (error instanceof ApiError && error.code === 'network_error' && error.status === 0) {
        throw new ApiError(error.code, '本机工作台服务未响应。');
      }
      throw error;
    }
    if (!info || (info.mode !== 'center' && info.mode !== 'runner')) {
      throw new ApiError('incompatible_response', '本机页面类型无法识别，请更新 Coordica。');
    }
    return { mode: info.mode, ...(typeof info.center_console_url === 'string' ? { center_console_url: info.center_console_url } : {}), ...(info.update_supported === true ? { update_supported: true } : {}) };
  }

  async snapshot(signal?: AbortSignal): Promise<NodeSnapshot> {
    let snapshot: NodeSnapshot;
    try {
      snapshot = await this.transport.read<NodeSnapshot>('/local/state', signal);
    } catch (error) {
      if (error instanceof ApiError && error.code === 'network_error' && error.status === 0) {
        throw new ApiError(error.code, '本机 Runner 工作台未响应。请检查本机 Runner 是否仍在运行。如已退出，请联系中心 Owner 核对配对状态。');
      }
      throw error;
    }
    if (!snapshot || snapshot.api_version !== 'v1' || typeof snapshot.node?.id !== 'string' || !snapshot.node.id.trim()
      || typeof snapshot.node.name !== 'string' || typeof snapshot.node.platform !== 'string'
      || typeof snapshot.project_name !== 'string' || typeof snapshot.project_paused !== 'boolean'
      || (snapshot.node.tools != null && (!Array.isArray(snapshot.node.tools)
        || snapshot.node.tools.some(tool => !tool || typeof tool.tool !== 'string')))
      || !(snapshot.node.capabilities === null || Array.isArray(snapshot.node.capabilities))
      || (snapshot.node.capabilities ?? []).some((capability) => !capability || typeof capability.tool !== 'string')
      || !(['tasks', 'runs', 'requirements'] as const).every((key) => Array.isArray(snapshot[key]))) {
      throw new ApiError('incompatible_response', '本机状态契约不兼容，请更新 Coordica。');
    }
    if (snapshot.node.revoked) throw new ApiError('forbidden', '节点已撤销，请联系 Owner 核对配对状态。', 403);
    if (!validRunnerAccess(snapshot.workspace_access, snapshot.node.id)
      || (snapshot.workspace_access && Boolean(snapshot.workspace_access.project_id) !== Boolean(snapshot.project_name))) {
      throw new ApiError('incompatible_response', '本机角色或项目权限不匹配，已停止显示。');
    }
    const ownRuns = snapshot.runs ?? [];
    if (ownRuns.some((run) => !run || typeof run.started_at !== 'string')) {
      throw new ApiError('incompatible_response', '本机执行记录格式无效，请更新 Coordica。');
    }
    const tasks = new Map(snapshot.tasks?.map(task => [task?.id, task]));
    const assignedIDs = snapshot.assigned_task_ids ?? [];
    if (!Array.isArray(assignedIDs) || assignedIDs.some(id => {
      const task = tasks.get(id);
      return typeof id !== 'string' || !id || !task || (task.assigned_node_id && task.assigned_node_id !== snapshot.node.id);
    })) throw new ApiError('incompatible_response', '本机主责任务记录无效。');

    const runTasks = new Map(ownRuns.map(run => [run.id, run.task_id]));
    const runTaskIDs = new Set(runTasks.values());
    const assigned = new Set(assignedIDs);
    const historyIDs = snapshot.historical_task_ids ?? [];
    if (!Array.isArray(historyIDs) || new Set(historyIDs).size !== historyIDs.length || historyIDs.some(id => {
      const task = tasks.get(id);
      return typeof id !== 'string' || !task || assigned.has(id) || !runTaskIDs.has(id)
        || !task.current_run_id || runTasks.get(task.current_run_id) !== id;
    })) throw new ApiError('incompatible_response', '本机历史任务关联无效，已停止显示。');
    if (ownRuns.some(run => run.node_id !== snapshot.node.id || !run.id || !run.task_id)
      || (snapshot.requirements ?? []).some(r => !r || r.source_node_id !== snapshot.node.id || typeof r.created_at !== 'string')
      || (snapshot.tasks ?? []).some(task => !task || !runTaskIDs.has(task.id))
      || assignedIDs.some(id => !runTaskIDs.has(id))) {
      throw new ApiError('incompatible_response', '本机状态包含不属于此节点的记录，已停止显示。');
    }
    const projection = snapshot.workbench;
    const reviews = new Map(Array.isArray(projection?.reviews) ? projection.reviews.map(r => [r?.id, r]) : []);
    const reqIDs = new Set((snapshot.requirements ?? []).map(r => r.id));
    const runsByID = new Map(ownRuns.map(run => [run.id, run]));
    if (projection && (!Array.isArray(projection.reviews) || !Array.isArray(projection.documents) || !Array.isArray(projection.tests)
      || (projection.claimed_requirements != null && (!Array.isArray(projection.claimed_requirements) ||
        projection.claimed_requirements.some(item => !item || !item.requirement_id || !item.task_id || !item.run_id
          || !Number.isSafeInteger(item.content_revision) || item.content_revision < 1 || typeof item.title !== 'string' || typeof item.body !== 'string'
          || runTasks.get(item.run_id) !== item.task_id || runsByID.get(item.run_id)?.requirement_revisions?.[item.requirement_id] !== item.content_revision)))
      || projection.reviews.some(r => !r || !r.id || !runTaskIDs.has(r.task_id) || (r.run_id && (() => {
        const run = runsByID.get(r.run_id);
        if (!run || run.task_id !== r.task_id) return true;
        return r.id === run.id ? run.kind !== 'review' || r.candidate_id !== run.candidate_id || r.commit !== run.base
          : run.kind !== 'implement' || r.candidate_id !== r.id;
      })()))
      || projection.tests.some(t => !t || !t.id || !t.task_id || !(runTasks.get(t.id) === t.task_id
        || (reviews.get(t.id)?.task_id === t.task_id && reviews.get(t.id)?.commit === t.commit))
        || !Number.isSafeInteger(t.passed) || !Number.isSafeInteger(t.failed) || t.passed < 0 || t.failed < 0)
      || projection.documents.some(d => !d || !reqIDs.has(d.requirement_id))
      || (projection.shared_documents != null && (!Array.isArray(projection.shared_documents)
        || projection.shared_documents.some(d => !d || d.node_id !== snapshot.node.id || !d.id || !Number.isSafeInteger(d.version) || d.version <= 0
          || typeof d.body !== 'string' || typeof d.title !== 'string' || !/^[0-9a-f]{64}$/.test(d.digest)))))) {
      throw new ApiError('incompatible_response', '本机回执包含不属于此节点的记录，已停止显示。');
    }
    return snapshot;
  }

  async dshCli(): Promise<LocalDSHCLI> {
    const result = await this.transport.read<LocalDSHCLI>('/local/dsh-cli');
    if (!validDSHCLI(result)) throw new ApiError('incompatible_response', '本机 CLI 配置回执格式不兼容。');
    return result;
  }

  async configureDSHCLI(executable: string): Promise<LocalDSHCLI> {
    return this.transport.write<LocalDSHCLI>('/local/dsh-cli', { executable }, undefined,
      { 'X-Coordica-Local': '1' }, result => validDSHCLI(result) && result.override === executable);
  }

  async submitRequirement(proposal: RequirementProposal, expectedNodeID: string): Promise<Requirement> {
    if (!expectedNodeID?.trim()) throw new ApiError('incompatible_response', '无法核对本机节点，请先刷新本机状态。');
    const title = proposalText(proposal.title);
    const body = proposalText(proposal.body);
    try {
      return await this.transport.write<Requirement>('/local/requirements', proposal, undefined, { 'X-Coordica-Local': '1' },
        (receipt) => receipt?.source_node_id === expectedNodeID && typeof receipt.id === 'string' && receipt.id.trim().length > 0
          && receipt.version === 1 && (receipt.content_revision === undefined || receipt.content_revision === 1)
          && (receipt.state === undefined || receipt.state === 'active')
          && title !== '' && body !== '' && receipt.title === title && receipt.body === body
          && (receipt.related_task_id ?? '') === (proposal.related_task_id ?? '')
          && typeof receipt.created_at === 'string' && /^\d{4}-\d{2}-\d{2}T/.test(receipt.created_at)
          && receipt.created_at !== '0001-01-01T00:00:00Z' && Number.isFinite(Date.parse(receipt.created_at)),
        expectedNodeID);
    } catch (error) {
      if (!isWriteReceiptUnconfirmed(error)) throw error;
      throw new ApiError(
        'requirement_receipt_unconfirmed',
        '未收到提交回执。请先核对本机提交记录，或留在此页，保持原文不变再提交一次。重新加载会清空表单。',
      );
    }
  }
}
