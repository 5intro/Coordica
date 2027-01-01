import type { Node, Snapshot, Task } from '../api.generated';
import { awaitingFirstClaimInSnapshot, currentTaskRun } from './taskState';

export function recordedNodeName(nodes: readonly Node[] | null, id: string): string {
  const node = nodes?.find((item) => item.id === id);
  if (!node?.name) return `节点名称暂缺（${id}）`;
  if (nodes?.some((item) => item.id !== id && item.name === node.name)) return `${node.name}（${id}）`;
  return node.name;
}

export function TaskPreviewNodes({ task, snapshot, snapshotStale }: { task: Task; snapshot: Snapshot; snapshotStale: boolean }) {
  if (task.verification) return null;
  const sources = new Set((task.requirement_ids ?? []).map((id) => {
    const requirement = snapshot.requirements?.find((item) => item.id === id);
    if (!requirement) return '需求记录暂缺';
    return requirement.source_node_id ? recordedNodeName(snapshot.nodes, requirement.source_node_id) : '未记录提交节点';
  }));

  // Only the task contract can name a designated runner. The source and the
  // node on a Run answer separate questions.
  const designatedId = task.development_node_id || (task.tool === 'codex' ? task.codex_pilot_node_id : undefined) || task.assigned_node_id;
  const run = currentTaskRun(task, snapshot.runs);
  let claim: string | undefined;
  if (snapshotStale) {
    claim = '中心状态未刷新，领取状态待核对';
  } else if (awaitingFirstClaimInSnapshot(task, snapshot.runs)) {
    claim = '尚未领取';
  } else if (run?.kind === 'implement' && run.tool === task.tool && run.node_id && run.node_id !== 'center'
    && (!designatedId || run.node_id === designatedId)) {
    claim = `已领取 · ${recordedNodeName(snapshot.nodes, run.node_id)}`;
  } else if (task.state === 'ready' || task.state === 'executing') {
    claim = '领取状态待核对';
  }

  return <dl className="inspection-task-nodes">
    {sources.size > 0 && <><dt>提交需求的节点</dt><dd>{[...sources].join('、')}</dd></>}
    <dt>指定执行节点</dt><dd>{designatedId ? recordedNodeName(snapshot.nodes, designatedId) : '未指定'}</dd>
    {claim && <><dt>领取状态</dt><dd>{claim}</dd></>}
  </dl>;
}
