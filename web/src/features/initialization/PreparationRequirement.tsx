import { useEffect, useRef, useState, type ReactNode } from 'react';
import type { InitializationRequirementSource, Requirement, WorkContext, WorkReference } from '../../api.generated';
import type { ApiClient } from '../../api/client';
import { routeEvent, useRouteField } from '../../hooks/useRouteField';

function active(requirement: Requirement) {
  return !requirement.state || requirement.state === 'active';
}

function referenceKey(ref: WorkReference) {
  return [ref.id, ref.version, ref.revision, ref.stamp].join('.');
}

export async function readRequirementReference(client: ApiClient, requirement: Requirement, signal: AbortSignal) {
  const anchor = { kind: 'requirement', id: requirement.id };
  const { current } = await client.query<WorkContext>('/work/context', { anchor, limit: 1 }, signal);
  const ref = current.reference;
  if (!current.available || current.stale || (current.state && current.state !== 'active') ||
    ref.kind !== anchor.kind || ref.id !== anchor.id || ref.version !== requirement.version ||
    ref.revision !== (requirement.content_revision ?? 1) || !/^[a-f0-9]{64}$/.test(ref.stamp)) {
    throw new Error('需求版本已变化');
  }
  return ref;
}

export function PrepareFromRequirement({ requirement, client }: { requirement: Requirement; client: ApiClient }) {
  const pending = useRef<AbortController>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(false);
  useEffect(() => {
    const cancel = () => pending.current?.abort();
    for (const event of ['hashchange', 'popstate', routeEvent]) window.addEventListener(event, cancel);
    return () => {
      cancel();
      for (const event of ['hashchange', 'popstate', routeEvent]) window.removeEventListener(event, cancel);
    };
  }, []);
  if (!active(requirement)) return null;
  async function choose() {
    const controller = new AbortController();
    pending.current = controller;
    setBusy(true);
    setError(false);
    try {
      const ref = await readRequirementReference(client, requirement, controller.signal);
      if (!controller.signal.aborted) {
        window.location.hash = 'initialization?source=' + encodeURIComponent(referenceKey(ref));
      }
    } catch {
      if (!controller.signal.aborted) setError(true);
    } finally {
      if (pending.current === controller) {
        pending.current = null;
        setBusy(false);
      }
    }
  }
  return <>
    <button className="secondary" disabled={busy} onClick={() => void choose()}>带这版需求进入项目准备</button>
    {error && <p role="alert">无法核对所选版本，请刷新需求后重选。</p>}
  </>;
}

export function usePreparationRequirement(requirements: Requirement[], client: ApiClient, snapshotStale: boolean) {
  const [requested, setRequested] = useRouteField('initialization', 'source');
  const [, id, version, revision] = /^([a-zA-Z0-9_-]{1,128})\.([1-9][0-9]{0,15})\.([1-9][0-9]{0,15})\.[a-f0-9]{64}$/.exec(requested) ?? [];
  const record = requirements.find(item => item.id === id);
  const eligible = !!record && active(record) && !snapshotStale &&
    String(record.version) === version && String(record.content_revision ?? 1) === revision;
  const [verification, setVerification] = useState<{ key: string; ref?: WorkReference }>();
  useEffect(() => {
    if (!eligible || !record) {
      setVerification(undefined);
      return;
    }
    const controller = new AbortController();
    void readRequirementReference(client, record, controller.signal).then(ref => {
      if (!controller.signal.aborted) setVerification({ key: requested, ref: referenceKey(ref) === requested ? ref : undefined });
    }).catch(() => {
      if (!controller.signal.aborted) setVerification({ key: requested });
    });
    return () => controller.abort();
  }, [client, eligible, record?.id, record?.version, requested]);
  const result = eligible && verification?.key === requested ? verification : undefined;
  return { requested, id, revision, record, reference: result?.ref, checking: eligible && !result, clear: () => setRequested('') };
}

export function PreparationRequirementPreview({ selection }: { selection: ReturnType<typeof usePreparationRequirement> }) {
  if (!selection.requested) return null;
  const { id, revision, record, reference, checking } = selection;
  return <section className="panel" aria-labelledby="preparation-source-preview">
    <h2 id="preparation-source-preview">所选需求</h2>
    {id && <p><code>{id}</code> · 内容版本 v{revision}</p>}
    {reference && record ? <>
      <h3>{record.title}</h3>
      <p className="preserve-lines">{record.body}</p>
      <p className="muted">开始访谈后才记录此来源。</p>
    </> : <p role="status">{checking ? '正在核对需求版本…' : '无法核对所选版本，请回需求池重新选择。'}</p>}
    <p><a href={id ? '#requirements?id=' + encodeURIComponent(id) : '#requirements'}>返回需求池</a></p>
    <p><a href="#initialization">打开常规项目准备</a></p>
  </section>;
}

export function InitializationRequirementReceipt({ source, verified, confirmed, children }: {
  source: InitializationRequirementSource; verified: boolean; confirmed: boolean; children?: ReactNode;
}) {
  return <section className="panel" aria-labelledby="preparation-source-receipt">
    <h2 id="preparation-source-receipt">访谈来源</h2>
    <p><code>{source.id}</code> · 内容版本 v{source.content_revision}</p>
    <p role="status">{verified ? '已核对原需求版本' : confirmed ? '无法核对原需求版本' : '无法核对原需求版本，请回需求池重新选择。'}</p>
    <details>
      <summary>来源摘要</summary>
      <code>{source.content_digest || '未保留摘要'}</code>
    </details>
    {children ?? <p><a href={'#requirements?id=' + encodeURIComponent(source.id)}>打开需求及版本历史</a></p>}
  </section>;
}
