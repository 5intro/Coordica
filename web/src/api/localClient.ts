import type { LocalInfo as ProtocolLocalInfo, NodeSnapshot, Requirement, RequirementProposal } from '../api.generated';
import { ApiClient, ApiError, isWriteReceiptUnconfirmed } from './client';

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
    const info = await this.transport.read<LocalInfo>('/local/info', signal);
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
    if (!snapshot || snapshot.api_version !== 'v1' || typeof snapshot.node?.id !== 'string'
      || typeof snapshot.node.name !== 'string' || typeof snapshot.node.platform !== 'string'
      || typeof snapshot.project_name !== 'string' || typeof snapshot.project_paused !== 'boolean'
      || !(snapshot.node.capabilities === null || Array.isArray(snapshot.node.capabilities))
      || (snapshot.node.capabilities ?? []).some((capability) => !capability || typeof capability.tool !== 'string')
      || !(['tasks', 'runs', 'requirements'] as const).every((key) => Array.isArray(snapshot[key]))) {
      throw new ApiError('incompatible_response', '本机状态契约不兼容，请更新 Coordica。');
    }
    const ownRuns = snapshot.runs ?? [];
    if (ownRuns.some((run) => !run || typeof run.started_at !== 'string')) {
      throw new ApiError('incompatible_response', '本机执行记录格式无效，请更新 Coordica。');
    }
    const assignedIDs = snapshot.assigned_task_ids ?? [];
    if (!Array.isArray(assignedIDs) || assignedIDs.some(id => typeof id !== 'string' || !id || !(snapshot.tasks ?? []).some(t => t?.id === id))) {
      throw new ApiError('incompatible_response', '本机主责任务记录无效。');
    }
    const taskIDs = new Set([...ownRuns.map((run) => run.task_id), ...assignedIDs]);
    if (ownRuns.some((run) => !run || run.node_id !== snapshot.node.id || typeof run.started_at !== 'string')
      || (snapshot.requirements ?? []).some((requirement) => !requirement || requirement.source_node_id !== snapshot.node.id || typeof requirement.created_at !== 'string')
      || (snapshot.tasks ?? []).some((task) => !task || !taskIDs.has(task.id))) {
      throw new ApiError('incompatible_response', '本机状态包含不属于此节点的记录，已停止显示。');
    }
    const projection = snapshot.workbench;
    const reqIDs = new Set((snapshot.requirements ?? []).map(r => r.id));
    if (projection && (!Array.isArray(projection.reviews) || !Array.isArray(projection.documents) || !Array.isArray(projection.tests)
      || projection.reviews.some(r => !r || !taskIDs.has(r.task_id))
      || projection.tests.some(r => !r || !taskIDs.has(r.task_id))
      || projection.documents.some(d => !d || !reqIDs.has(d.requirement_id))
      || (projection.shared_documents !== undefined && (!Array.isArray(projection.shared_documents)
        || projection.shared_documents.some(d => !d || d.node_id !== snapshot.node.id || !d.id || d.version <= 0
          || typeof d.body !== 'string' || typeof d.title !== 'string' || !/^[0-9a-f]{64}$/.test(d.digest)))))) {
      throw new ApiError('incompatible_response', '本机回执包含不属于此节点的记录，已停止显示。');
    }
    return snapshot;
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
