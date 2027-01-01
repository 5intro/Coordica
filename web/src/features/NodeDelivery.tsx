import type { Candidate, CheckResult, Node, Project, Snapshot } from '../api.generated';
import { nodeIdentity } from './WorkShares';

export type DeliveryMode = 'center' | 'node' | 'node_center_merge';
export type DeliveryNode = Node & { node_delivery_repository?: string };
export type DeliverySnapshot = { node_delivery_supported?: boolean; node_center_merge_supported?: boolean };
export type NodeDeliveryReceipt = {
  node_id: string; phase: string; head: string; checks?: CheckResult[] | null;
  self_review: boolean; pull_request_number?: number; wait_reason?: string; quiescent?: boolean;
};

export function deliveryMode(project: Project): DeliveryMode {
  const publication = project.publication as (Project['publication'] & { delivery_mode?: string }) | undefined;
  return publication?.delivery_mode === 'node_center_merge' ? 'node_center_merge' : publication?.delivery_mode === 'node' ? 'node' : 'center';
}

function expectedRepo(project: Project) {
  // Match the server's HTTPS GitHub identity shape; never display URL credentials.
  const match = /^https:\/\/github\.com\/([A-Za-z0-9][A-Za-z0-9_.-]{0,99})\/([A-Za-z0-9][A-Za-z0-9_.-]{0,99})$/.exec(project.repository_url);
  if (!match || match[1].includes('..') || match[2].includes('..')) return '';
  return `${match[1]}/${match[2].replace(/\.git$/, '')}`;
}

export function NodeDeliveryCapabilities({ project, nodes, mode = 'node' }: { project: Project; nodes: DeliveryNode[]; mode?: DeliveryMode }) {
  const repo = expectedRepo(project);
  return <div className="settings-advanced">
    <p>外部主责 Runner 必须先完成工作份额绑定，并在本机配置该项目仓库的独立 GitHub 授权。凭据文件留在 Runner，本页面不收集凭据。</p>
    <p>中心仍独立核对固定候选、必需检查、审查及分支规则；权限不足、离线或旧节点不支持时保留等待，不回退为中心代传。</p>
    {mode === 'node_center_merge' && <p>开发主责本机自测、记录自审并创建或更新 PR；独立复核由其他合格节点承担，不得由开发者替代。最终合并仅由 Center 按现有授权与 GitHub 门禁执行。无合格复核节点则等待。</p>}
    {!repo && <p className="hold">项目仓库需为有效的 HTTPS GitHub 地址。</p>}
    {nodes.length ? <ul>{nodes.map((node) => {
      const match = Boolean(repo && node.node_delivery_repository === repo);
      const status = node.revoked ? '授权已撤销' : node.draining || node.disabled_new_work ? '暂停领取' :
        node.local_center ? mode==='node' ? '旧节点合并模式不支持内置 Center 承担交付；切换前需核对其领取资格' : '内置 Center 使用中心发布主体，不要求外部 Runner 仓库配置；适配器和权限由中心核验' :
        mode==='node_center_merge' && node.node_center_merge_version!==1 ? '未报告兼容的 Center 最终合并能力；等待升级核验' :
        match ? '已报告匹配仓库配置，实际权限与连通性待中心核验' :
          node.node_delivery_repository ? '报告仓库与项目不符，等待调整' : '未报告适用配置或旧版节点，等待核验';
      return <li key={node.id}>{nodeIdentity(node.id, nodes)}：{status}</li>;
    })}</ul> : <p>暂无配对节点；保存配置后仍等待符合条件的主责节点。</p>}
    <details><summary>节点启动配置说明</summary><p>在各自主责 Runner 本地启动配置中设 node_delivery_repository 为项目的 owner/repo，node_delivery_token_file 为本机受保护的凭据文件路径。请按仓库接入文档准备，不复制密钥给 Center。所报告配置不是 GitHub 权限已通过验证的证明。</p></details>
  </div>;
}

const phaseLabels: Record<string, string> = {
  waiting: '等待主责节点完成交付准备', test: '等待主责节点自测', branch: '等待分支交付', pr: '等待 PR 回执',
  review_wait: '等待中心核对 GitHub 检查与审查', merge: '等待节点合并操作及核对',
  merged: '节点报告已合并', failed: '节点自测失败',
};

const deliveryWaitLabels: Record<string, string> = {
  unassigned_share: '尚未分配工作份额', unbound_node: '尚未绑定主责节点',
  revoked_node: '主责节点授权已撤销', node_disabled: '主责节点暂停领取',
  offline_node: '主责节点离线', node_delivery_unavailable: '主责节点缺少匹配的自主交付配置',
  awaiting_node: '等待主责节点连接并核对交付授权',
  local_check_failed: '主责节点自测未通过', remote_permission: 'GitHub 授权或权限不足',
  remote_check_pending: '等待 GitHub 必需检查或独立审查', branch_changed: '远端分支发生变化，需要核对',
  timeout: '交付操作超时，保留原回执', network_or_operation: '网络或操作未确认，请核对原交付记录',
};

export function NodeDeliveryEvidence({ candidate, snapshot, retryTest, busy = false, effectivePublisher }: { candidate: Candidate & { node_delivery?: NodeDeliveryReceipt | null }; snapshot: Snapshot; retryTest?: () => void; busy?: boolean; effectivePublisher?: string }) {
  const receipt = candidate.node_delivery;
  // Historical node delivery stays visible after a policy change; do not infer
  // completion or capability from the current mode.
  const actualMember = effectivePublisher==='node_pr_and_merge'||effectivePublisher==='node_pr_center_merge';
  if (!receipt && (effectivePublisher ? !actualMember : !snapshot.project || deliveryMode(snapshot.project) === 'center')) return null;
  const hybrid = effectivePublisher ? effectivePublisher==='node_pr_center_merge' : !!snapshot.project && deliveryMode(snapshot.project) === 'node_center_merge';
  const task = snapshot.tasks?.find(t => t.id === candidate.task_id);
  const source = snapshot.runs?.find(run=>run.id===candidate.source_run_id&&run.task_id===candidate.task_id);
  const localProducer=source&&snapshot.nodes?.find(node=>node.id===source.node_id)?.local_center;
  if(!effectivePublisher&&!receipt&&localProducer&&hybrid)return <section aria-label="节点自主交付"><h3>原机交付</h3><p>原实现来自内置 Center；实际发布责任及中心适配器仍需核对，不把内置执行节点当作外部 Runner。</p></section>;
  if (!receipt) return <section aria-label="节点自主交付"><h3>节点自主交付</h3>
    <p>仍无节点交付回执。等待中心固定并授权主责节点，不自动改为中心代传。</p>
    {task?.dispatch_wait_reason && <p>当前派发等待：{task.dispatch_wait_reason === 'node_delivery_unavailable' ? '主责节点缺少匹配的自主交付配置' : '请查看任务详情'}</p>}
  </section>;
  const historical = !receipt.head || receipt.head !== candidate.commit || Boolean(effectivePublisher&&!actualMember);
  const exactMerged = !historical && receipt.phase === 'merged' && candidate.state === 'landed'
    && candidate.pull_request?.state === 'merged' && candidate.pull_request.head === receipt.head
    && Boolean(candidate.pull_request.merge_commit) && candidate.pull_request.number === receipt.pull_request_number;
  return <section aria-label="节点自主交付" className="form-stack">
    <h3>节点自主交付</h3>
    <p>{nodeIdentity(receipt.node_id, snapshot.nodes ?? [])} · {hybrid && receipt.phase === 'review_wait' ? '等待独立复核与中心核对 GitHub 检查' : phaseLabels[receipt.phase] ?? '未知阶段，请等待中心核对'}</p>
    {hybrid && <p>成员自测交付、Center 最终合并。历史交付回执以其原授权方式为准；此处不授予合并权限。</p>}
    {receipt.wait_reason && <p className="hold">{deliveryWaitLabels[receipt.wait_reason] ?? '交付等待原因尚未核实'}；不会自动改派或重复合并。</p>}
    {receipt.phase === 'failed' && receipt.quiescent !== true && <p className="hold">原本机检查尚未确认停止，不允许重试。</p>}
    {!historical && candidate.state === 'reviewing' && receipt.phase === 'failed' && receipt.quiescent === true && !receipt.pull_request_number && retryTest && <button type="button" disabled={busy} onClick={retryTest}>重试主责节点自测</button>}
    <p>固定提交：<code>{receipt.head || '未报告'}</code>{historical && <strong> · 历史或不匹配版本，不作为当前候选证据</strong>}</p>
    {receipt.pull_request_number && <p>节点回执 PR #{receipt.pull_request_number}（GitHub 实际状态以中心独立读回为准）</p>}
    <p>{receipt.self_review ? '节点已记录自审' : '尚无节点自审记录'}；自审不替代 GitHub 要求的独立审批。</p>
    {receipt.checks?.length ? <ul>{receipt.checks.map((check, index) =>
      <li key={index}>{check.name} · {check.passed ? '通过' : '未通过'} · 退出码 {check.exit_code}</li>)}</ul> : <p>尚无节点自测项目回执。</p>}
    {exactMerged ? <p>中心已核对固定 PR 合并回执。</p> : receipt.phase === 'merged' &&
      <p className="hold">节点已报告合并；中心尚未核对当前候选的最终合并证据，不视为已交付。</p>}
  </section>;
}
