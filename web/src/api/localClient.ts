import type { LocalInfo as ProtocolLocalInfo, NodeSnapshot, Requirement, RequirementProposal } from '../api.generated';
import { ApiClient, ApiError, isWriteReceiptUnconfirmed } from './client';

export interface LocalInfo extends Omit<ProtocolLocalInfo, 'mode'> {
  mode: 'center' | 'runner';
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
    return { mode: info.mode, ...(typeof info.center_console_url === 'string' ? { center_console_url: info.center_console_url } : {}) };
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
    const taskIDs = new Set(ownRuns.map((run) => run.task_id));
    if (ownRuns.some((run) => !run || run.node_id !== snapshot.node.id || typeof run.started_at !== 'string')
      || (snapshot.requirements ?? []).some((requirement) => !requirement || requirement.source_node_id !== snapshot.node.id || typeof requirement.created_at !== 'string')
      || (snapshot.tasks ?? []).some((task) => !task || !taskIDs.has(task.id))) {
      throw new ApiError('incompatible_response', '本机状态包含不属于此节点的记录，已停止显示。');
    }
    return snapshot;
  }

  async submitRequirement(proposal: RequirementProposal): Promise<Requirement> {
    try {
      return await this.transport.write('/local/requirements', proposal, undefined, { 'X-Coordica-Local': '1' });
    } catch (error) {
      if (!isWriteReceiptUnconfirmed(error)) throw error;
      throw new ApiError(
        'requirement_receipt_unconfirmed',
        '未收到提交回执。请先核对本机提交记录，或留在此页，保持原文不变再提交一次。重新加载会清空表单。',
      );
    }
  }
}
