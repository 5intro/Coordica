import { FixedCandidateHandoff } from '../FixedCandidateHandoff';
import type { Candidate, Snapshot } from '../../api.generated';
import { ApiClient } from '../../api/client';
import { Feedback, Status, reasonLabel, short, time } from '../../components/ui';
import { useAction } from '../../hooks/useAction';
import {PublicationResponsibility,usePublicationApprovalPreview} from '../PublicationResponsibility';
import {CandidateDeliveryMigration,activeDeliveryMigration} from '../CandidateDeliveryMigration';
import { NodeDeliveryEvidence } from '../NodeDelivery';
import { PullRequestStatus } from '../PullRequestStatus';
import { CandidateApproval } from './CandidateApproval';
import { CandidateChecks, CandidateReview, CandidateVersions } from './CandidateEvidence';
import { activeCandidate, candidateStageGuidance } from './candidateView';
import { CheckConfiguration } from './CheckConfiguration';
import { ReviewEvidenceRecovery } from './ReviewEvidenceRecovery';
import { ReviewExecutionComparison } from './ReviewExecutionComparison';
import { ReviewIssues } from './ReviewIssues';
import { IntegrationHoldStatus } from '../IntegrationHoldStatus';
import { integrationHold, unknownPublication } from '../integrationHoldModel';

type Props = { candidate: Candidate; snapshot: Snapshot; client: ApiClient; refresh: () => void; stale?: boolean };

export function CandidateDetail({ candidate, snapshot, client, refresh, stale=false }: Props) {
  const action = useAction(refresh);
  const waiting = Boolean(integrationHold(candidate));
  const remoteUnknown = unknownPublication(candidate);
  const task=snapshot.tasks?.find(t=>t.id===candidate.task_id);
  const publicationPreview=usePublicationApprovalPreview(client,snapshot,task,candidate,true,stale);
  const publicationBlocked=activeDeliveryMigration(candidate)||candidate.state==='review_only'||Boolean(publicationPreview.preview?.publication_blocked||publicationPreview.preview?.requires_publication_approval||publicationPreview.preview?.publisher==='review_only');
  const sourceRun = snapshot.runs?.find(run => run.id === candidate.source_run_id);
  const approve = () => {
    if(publicationBlocked||!publicationPreview.ready)return;
    if (window.confirm(`特别批准固定候选 ${candidate.commit}？仍需通过当前门禁，批准不等于运行版本启用。`)) {
      void action.execute(() => client.write<Candidate>(`/candidates/${encodeURIComponent(candidate.id)}/approve`, {
        expected_version: candidate.version,
      }), `已批准固定 C：${short(candidate.commit)}。`);
    }
  };
  return <article className="panel candidate-detail">
    <CandidateContext candidate={candidate} snapshot={snapshot} />
    {waiting && <IntegrationHoldStatus candidate={candidate} snapshot={snapshot} refresh={refresh} surface="candidate" stale={stale}/>}
    {snapshot.tasks?.find(t=>t.id===candidate.task_id)&&<FixedCandidateHandoff task={snapshot.tasks.find(t=>t.id===candidate.task_id)!} candidate={candidate} snapshot={snapshot} client={client} refresh={refresh} stale={stale || remoteUnknown}/>}
    <PublicationResponsibility state={publicationPreview} snapshot={snapshot}/>
    <CandidateDeliveryMigration key={candidate.id} candidate={candidate} snapshot={snapshot} client={client} refresh={refresh} stale={stale||remoteUnknown}/>
    <NodeDeliveryEvidence candidate={candidate} snapshot={snapshot} effectivePublisher={publicationPreview.preview?.publisher} busy={action.busy || stale || remoteUnknown || !publicationPreview.ready} retryTest={() => {
      if (window.confirm('确认重新执行原固定候选的主责节点自测？保留旧回执并重新核对授权，不会重新派发实现任务。')) {
        void action.execute(() => client.write<Candidate>(`/candidates/${encodeURIComponent(candidate.id)}/node-delivery-retry`, {
          expected_version: candidate.version,
        }), '已请求重新自测，等候原主责节点。');
      }
    }} />
    {candidate.pull_request && <PullRequestStatus candidate={candidate} client={client} refresh={refresh} stale={stale} />}
    {!waiting && candidate.detail && <p className="hold preserve-lines">{candidate.detail}</p>}
    <CandidateVersions candidate={candidate} sourceRun={sourceRun} />
    <CandidateApproval candidate={candidate} blocked={publicationBlocked} busy={action.busy || stale || remoteUnknown || !publicationPreview.ready} approve={approve} />
    <Feedback {...action} />
    <CandidateReview candidate={candidate} />
    <ReviewIssues key={`${candidate.id}:${candidate.commit}`} candidate={candidate} client={client} refresh={refresh} />
    <CheckConfiguration candidate={candidate} snapshot={snapshot} client={client} refresh={refresh} />
    <ReviewEvidenceRecovery candidate={candidate} snapshot={snapshot} client={client} refresh={refresh}/>
    <CandidateChecks candidate={candidate} />
    <ReviewExecutionComparison candidate={candidate} snapshot={snapshot}/>
    <p className="fine-print">{publicationBlocked?'此候选仅保留审查与原材料，或需要新的独立发布授权；不会自动合并。':'普通候选由中心自动放行（受当前授权与全部门禁约束）。'}已进入主线与运行版本启用分别记录。</p>
  </article>;
}

function CandidateContext({ candidate, snapshot }: Pick<Props, 'candidate' | 'snapshot'>) {
  const task = snapshot.tasks?.find((item) => item.id === candidate.task_id);
  return <>
    <div className="record-meta">
      <details><summary>技术详情</summary><code>{candidate.id}</code>
        <p>政策 v{candidate.policy_version} · 授权 v{candidate.authorization_version}</p>
      </details>
      <Status value={candidate.state} />
    </div>
    <h2>{task?.title || '未命名任务'}</h2>
    <a className="pool-detail-link" href={`#candidates?id=${encodeURIComponent(candidate.id)}`}>审查永久链接</a>
    <p>开发任务：<a href={`#tasks?id=${encodeURIComponent(candidate.task_id)}`}>{task?.title ?? '未命名任务'}</a></p>
    <div>需求：{task?.requirement_ids?.length ? task.requirement_ids.map((id) =>
      <a className="data-row" key={id} href={`#requirements?id=${encodeURIComponent(id)}`}>
        {snapshot.requirements?.find((item) => item.id === id)?.title ?? '关联需求'} →
      </a>) : '快照中未提供关联需求'}
    </div>
    {candidateStageGuidance[candidate.state] && <p>{candidateStageGuidance[candidate.state]}</p>}
    {activeCandidate(candidate.state) && task?.hold_reason && <p className="hold">
      任务受阻：{reasonLabel(task.hold_reason)}。请先查看开发任务中的原因与可用操作。
    </p>}
    <p className="muted">{time(candidate.created_at)}</p>
  </>;
}
