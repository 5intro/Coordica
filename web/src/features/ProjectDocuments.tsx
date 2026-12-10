import type { Snapshot } from '../api.generated';
import { Empty, SectionTitle, time } from '../components/ui';
import { BaselineFields } from './initialization/BaselineView';
import { InitializationRequirementReceipt } from './initialization/PreparationRequirement';
import './project-documents.css';

type Props = {
  snapshot: Pick<Snapshot, 'project' | 'initialization' | 'initialization_source_verified' | 'events'>;
  snapshotStale?: boolean;
};

export function ProjectDocuments({ snapshot, snapshotStale = false }: Props) {
  const current = snapshot.initialization;
  const project = snapshot.project;
  const confirmed = current?.status === 'initialized' && current.version > 0
    && current.approved_version === current.version && /^[a-f0-9]{64}$/.test(current.approved_digest)
    && current.approved_digest === current.digest && current.approved_baseline;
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

  const receipt = snapshot.events?.find(event => event.kind === 'initialization.confirmed'
    && event.object_id === project.id && event.detail === current.approved_digest);
  const source = current.source_requirement;
  return <>
    <SectionTitle title="项目文档" actions={<a className="secondary" href="#initialization">查看项目准备</a>} />
    <div className="project-documents-layout">
      <section className="panel" aria-labelledby="documents-contents">
        <h2 id="documents-contents">已确认项目约定</h2>
        <BaselineFields baseline={confirmed} />
      </section>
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
          {!receipt && <p className="muted">当前快照没有此版本的确认事件。</p>}
          <a href="#audit">查看审计记录</a>
        </section>
        {source && <InitializationRequirementReceipt source={source} confirmed
          verified={!snapshotStale && snapshot.initialization_source_verified === true} />}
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
