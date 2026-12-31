import type { Snapshot } from '../api.generated';
import type { ApiClient } from '../api/client';
import { Empty, SectionTitle, time } from '../components/ui';
import { BaselineFields } from './initialization/BaselineView';
import { InitializationRequirementReceipt } from './initialization/PreparationRequirement';
import { confirmedInitialization, useInitializationConfirmation } from './initialization/useInitializationConfirmation';
import { DocumentProposals } from './DocumentProposals';
import type { GenerationSnapshot } from './DocumentGeneration';
import './project-documents.css';

type Props = {
  snapshot: GenerationSnapshot & Pick<Snapshot, 'initialization' | 'initialization_source_verified' | 'events'> & Partial<Pick<Snapshot, 'nodes'>>;
  client: ApiClient;
  snapshotStale?: boolean;
};

function requirementRevisionLink(id: string, revision: number) {
  return `#requirements?id=${encodeURIComponent(id)}&revision=${revision}`;
}

export function ProjectDocuments({ snapshot, client, snapshotStale = false }: Props) {
  const current = snapshot.initialization;
  const project = snapshot.project;
  const confirmed = confirmedInitialization(current);
  const { event: receipt, message } = useInitializationConfirmation(snapshot, client, !snapshotStale);
  if (!confirmed || !current || !project) {
    return <>
      <SectionTitle title="项目文档" />
      <section className="panel">
        <Empty title={current?.status === 'initialized' ? '已确认约定的版本证据不完整' : '当前项目约定尚未确认'}>
          <a href="#initialization">查看项目准备</a>
        </Empty>
      </section>
    </>;
  }

  const source = current.source_requirement;
  const latest = snapshotStale ? undefined : snapshot.requirements?.find((requirement) => requirement.id === source?.id);
  const latestRevision = latest && (latest.content_revision ?? 1);
  return <>
    <SectionTitle title="项目文档" actions={<a className="secondary" href="#initialization">查看项目准备</a>} />
    <div className="project-documents-layout">
      <div className="project-document-content">
        <DocumentProposals key={JSON.stringify([project.id, confirmed.version, confirmed.digest])}
          client={client} snapshot={snapshot} nodes={snapshot.nodes ?? []} projectID={project.id} baselineVersion={confirmed.version} baselineDigest={confirmed.digest} stale={snapshotStale} />
        <section className="panel" aria-labelledby="documents-contents">
          <h2 id="documents-contents">已确认项目约定</h2>
          <BaselineFields baseline={confirmed.baseline} />
        </section>
      </div>
      <aside aria-label="约定来源与确认记录">
        <section className="panel" aria-labelledby="documents-confirmation">
          <h2 id="documents-confirmation">确认记录</h2>
          <dl className="facts">
            <dt>确认版本</dt><dd>v{current.approved_version}</dd>
            <dt>确认摘要</dt><dd><code>{current.approved_digest}</code></dd>
            {receipt && <>
              <dt>确认时间</dt><dd><time dateTime={receipt.time} title={receipt.time}>{time(receipt.time)}</time></dd>
              <dt>操作者</dt><dd>{receipt.actor}</dd>
              <dt>审计序号</dt><dd>#{receipt.sequence}</dd>
            </>}
          </dl>
          {message && <p className="muted" role="status">{message}</p>}
          {receipt ? <a href={`#audit?id=${receipt.sequence}`}>查看审计记录</a> :
            <a href="#audit">查看近期审计</a>}
        </section>
        {source && <InitializationRequirementReceipt source={source} confirmed
          verified={!snapshotStale && snapshot.initialization_source_verified === true}>
          {latestRevision === undefined || latestRevision < source.content_revision
            ? <p role="status">暂时无法核对当前需求版本。</p>
            : latestRevision > source.content_revision
              ? <p>需求已更新至 v{latestRevision}{latest?.state === 'withdrawn' && '（已撤回）'}。现行约定仍引用 v{source.content_revision}。</p>
              : <p>当前需求版本为 v{latestRevision}{latest?.state === 'withdrawn' && '（已撤回）'}。</p>}
          <p><a href={requirementRevisionLink(source.id, source.content_revision)}>查看确认时引用的需求 v{source.content_revision}</a></p>
          {latestRevision !== undefined && latestRevision > source.content_revision &&
            <p><a href={requirementRevisionLink(source.id, latestRevision)}>查看当前需求 v{latestRevision}</a></p>}
        </InitializationRequirementReceipt>}
        <section className="panel" aria-labelledby="documents-source">
          <h2 id="documents-source">源码来源</h2>
          {current.source_sha ? <code>{current.source_sha}</code> :
            <p>{current.kind === 'new' ? '确认时目标分支尚无 Git 提交。' : '缺少来源提交记录。'}</p>}
          {!source && <p className="muted">此约定未记录可核对的需求版本来源。</p>}
        </section>
      </aside>
    </div>
  </>;
}
