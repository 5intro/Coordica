import { useState } from 'react';
import type { DocumentProposal, DocumentShare, DocumentShareRequest, Node } from '../api.generated';
import type { ApiClient } from '../api/client';
import { useAction } from '../hooks/useAction';
import { Feedback, Field } from '../components/ui';

type Props = {
  client: ApiClient; proposal: Pick<DocumentProposal,'id'|'project_id'|'digest'|'decision'>; shares: readonly DocumentShare[];
  nodes: readonly Node[]; stale: boolean; refresh: () => void;
};

export function DocumentShareControl({client, proposal, shares, nodes, stale, refresh}: Props) {
  const [nodeID, setNodeID] = useState('');
  const action = useAction(refresh);
  const selected = shares.find(s => s.document_id === proposal.id && s.node_id === nodeID);
  const version = proposal.decision?.document_version;
  async function change(target: string, kind: 'grant' | 'revoke') {
    if (!version || stale || action.busy || !target) return;
    const previous = shares.find(s => s.document_id === proposal.id && s.node_id === target);
    const request: DocumentShareRequest = {
      project_id: proposal.project_id, document_id: proposal.id, document_version: version,
      digest: proposal.digest, node_id: target, expected_version: previous?.version ?? 0, action: kind,
    };
    await action.execute(async () => {
      await client.write<DocumentShare>('/documents/proposals/share', request, undefined, {}, r =>
        r?.project_id === request.project_id && r.document_id === request.document_id && r.node_id === target &&
          r.document_version === version && r.digest === request.digest && r.version === request.expected_version + 1 &&
          r.revoked === (kind === 'revoke'));
    }, kind === 'grant' ? '此版本已共享给指定节点。' : '已撤销后续读取权限。');
  }
  if (!version || (!nodes.length && !shares.some(s => s.document_id === proposal.id))) return null;
  const active = shares.filter(s => s.document_id === proposal.id && !s.revoked && s.document_version === version);
  return <section className="panel">
    <h3>共享此确认版本给 Runner</h3>
    <p>仅共享此确认版本正文，不包含来源原文、Leader 私有记录及检查命令参数。授权只对所选节点及 v{version} 有效；撤销后无法再次读取，但不会抹除对方已经保存的副本。</p>
    <Feedback {...action} />
    <Field label="目标节点"><select value={nodeID} onChange={e => setNodeID(e.target.value)} disabled={stale || action.busy}>
      <option value="">请选择节点</option>{nodes.filter(n => !n.revoked).map(n => <option key={n.id} value={n.id}>{n.name} · {n.platform} · {n.id}</option>)}
    </select></Field>
    <button type="button" className="secondary" disabled={!nodeID || stale || action.busy || !!selected && !selected.revoked && selected.document_version === version && selected.digest === proposal.digest} onClick={() => void change(nodeID,'grant')}>共享此版本</button>
    {active.map(s => <div className="actions" key={s.id}><span>{nodes.find(n => n.id === s.node_id)?.name || s.node_id} · {s.node_id}</span>
      <button type="button" className="secondary" disabled={stale || action.busy} onClick={() => void change(s.node_id,'revoke')}>撤销共享</button></div>)}
  </section>;
}
