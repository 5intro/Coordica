import { useEffect, useRef, useState } from 'react';
import type { DocumentProposal, DocumentProposals as ProposalList, Node } from '../api.generated';
import { isWriteReceiptUnconfirmed, messageOf, type ApiClient } from '../api/client';
import { decideDocumentProposal, readDocumentProposals, type ProposalAction } from '../api/documentProposals';
import { Feedback, time } from '../components/ui';
import { DocumentShareControl } from './DocumentShareControl';
import { DocumentGeneration, generationContext, type GenerationSnapshot } from './DocumentGeneration';

type Props = { nodes?: readonly Node[]; client: ApiClient; snapshot: GenerationSnapshot; projectID: string; baselineVersion: number; baselineDigest: string; stale: boolean };
type View = { client: ApiClient; data?: ProposalList; busy?: boolean; error?: string };

export function DocumentProposals({ client, snapshot, projectID, baselineVersion, baselineDigest, stale, nodes = [] }: Props) {
  const [view, setView] = useState<View>();
  const [reload, setReload] = useState(0);
  const active = useRef<AbortController>(null);
  const deciding = useRef(false);
  const data = view?.client === client ? view.data : undefined;
  const error = view?.client === client ? view.error : undefined;
  const busy = view?.busy === true;
  const readOnly = stale || busy || !!error;
  const generation = generationContext(snapshot, baselineVersion, baselineDigest);
  const completedID = generation?.completed?.id;

  useEffect(() => {
    if (stale) return;
    const controller = new AbortController();
    active.current = controller;
    deciding.current = false;
    setView(prev => ({ client, data: prev?.client === client ? prev.data : undefined, busy: true }));
    void readDocumentProposals(client, projectID, controller.signal).then(result => {
      if (!controller.signal.aborted) setView({ client, data: result });
    }).catch(cause => {
      if (!controller.signal.aborted) setView({ client, error: messageOf(cause) || '暂时无法读取补充提案。' });
    });
    return () => controller.abort();
  }, [client, projectID, reload, stale, completedID]);

  function eligible(p: DocumentProposal) {
    return p.current && p.baseline_version === baselineVersion && p.baseline_digest === baselineDigest
      && p.base_document_version === data?.document_version;
  }

  async function decide(proposal: DocumentProposal, action: ProposalAction) {
    const scope = active.current;
    if (!scope || scope.signal.aborted || readOnly || deciding.current || !data || proposal.state !== 'pending'
      || (action === 'accept' && !eligible(proposal))) return;
    deciding.current = true;
    setView({ client, data, busy: true });
    try {
      const receipt = await decideDocumentProposal(client, proposal, action);
      if (scope.signal.aborted) return;
      const document_version = action === 'accept' ? receipt.decision!.document_version : data.document_version;
      setView({ client, data: { ...data, document_version, proposals: (data.proposals ?? []).map(item =>
        item.id === proposal.id ? { ...item, state: receipt.state, version: receipt.version, decision: receipt.decision } : item) } });
    } catch (failure) {
      if (scope.signal.aborted) return;
      setView({ client, data, error: isWriteReceiptUnconfirmed(failure)
        ? '决定回执未确认。请刷新提案核对原记录，系统不会自动重发。'
        : '决定未保存，请刷新提案后核对。' + messageOf(failure) });
    } finally {
      if (!scope.signal.aborted) deciding.current = false;
    }
  }

  if (!data?.proposals?.length && !error && !(data && generation) && !nodes.length) return null;
  return <section className="panel document-proposals" aria-labelledby="document-proposals-heading">
    <div className="actions">
      <h2 id="document-proposals-heading">文档补充提案</h2>
      <button className="text-button" type="button" disabled={stale || busy} onClick={() => setReload(value => value + 1)}>刷新提案</button>
    </div>
    <Feedback error={error} />
    {stale && <p role="status">中心连接异常，仅展示上次取得的记录。</p>}
    {data && nodes.length > 0 && <DocumentShareControl client={client}
      proposal={{id:'baseline',project_id:projectID,digest:baselineDigest,decision:{action:'accept',document_version:baselineVersion,actor_id:'',decided_at:''}}}
      shares={data.shares ?? []} nodes={nodes} stale={readOnly} refresh={() => setReload(value => value + 1)} />}
    {data && generation && <DocumentGeneration key={generation.key} client={client} context={generation} data={data} readOnly={readOnly} />}
    {!!data?.proposals?.length && <p className="muted">采纳仅追加文档补充，不改变已确认的执行基线或任务授权。</p>}
    {data?.proposals?.map(p => <ProposalRow key={p.id + ':' + p.digest} proposal={p} readOnly={readOnly} current={eligible(p)}
      decide={action => void decide(p, action)}
      shareControl={p.state === 'accepted' ? <DocumentShareControl client={client} proposal={p} shares={data?.shares ?? []}
        nodes={nodes} stale={readOnly} refresh={() => setReload(value => value + 1)} /> : undefined} />)}
  </section>;
}

function ProposalRow({ proposal: p, readOnly, current, decide, shareControl }: {
  proposal: DocumentProposal; readOnly: boolean; current: boolean; decide: (action: ProposalAction) => void; shareControl?: React.ReactNode;
}) {
  const label = p.state === 'accepted' ? `已采纳 · 补充 v${p.decision?.document_version}`
    : p.state === 'returned' ? '已退回' : current ? '待审阅' : '当前不可采纳';
  return <details className="document-proposal">
    <summary><strong>{p.title}</strong><span className="count">{label}</span></summary>
    <p className="preserve-lines">{p.body}</p>
    <dl className="facts">
      <dt>补充理由</dt><dd className="preserve-lines">{p.reason}</dd>
      <dt>影响范围</dt><dd className="preserve-lines">{p.impact}</dd>
      <dt>精确来源</dt><dd>
        <a href={`#requirements?id=${encodeURIComponent(p.source.id)}&revision=${p.source.content_revision}`}>
          查看来源需求 v{p.source.content_revision}
        </a> · <code>{p.source.id}</code>
      </dd>
      {p.decision && <>
        <dt>决定记录</dt><dd>{p.decision.actor_id} · <time dateTime={p.decision.decided_at} title={p.decision.decided_at}>{time(p.decision.decided_at)}</time></dd>
      </>}
    </dl>
    <details className="document-proposal-proof">
      <summary>查看版本与摘要</summary>
      <dl className="facts">
        <dt>提案</dt><dd><code>{p.id}</code> · v{p.version}</dd>
        <dt>提案摘要</dt><dd><code>{p.digest}</code></dd>
        <dt>需求摘要</dt><dd><code>{p.source.content_digest}</code></dd>
        <dt>执行基线</dt><dd>v{p.baseline_version} · <code>{p.baseline_digest}</code></dd>
        <dt>Leader 记录</dt><dd><code>{p.leader_run_id}</code> · 代次 {p.leader_generation} · 重试序号 {p.leader_attempt}</dd>
      </dl>
    </details>
    {shareControl}
    {p.state === 'pending' && <>
      {!current && <p className="muted">请核对来源与版本，或退回这份提案。</p>}
      <div className="actions">
        <button type="button" className="primary" disabled={readOnly || !current} onClick={() => decide('accept')}>采纳补充</button>
        <button type="button" className="secondary" disabled={readOnly} onClick={() => decide('return')}>退回提案</button>
      </div>
    </>}
  </details>;
}
