import type { Snapshot } from '../api.generated';
import { ApiClient } from '../api/client';
import { Feedback, SectionTitle } from '../components/ui';
import { useAction } from '../hooks/useAction';
import { AgreementRevision } from './initialization/AgreementRevision';
import { BaselineView, InitializationConfirmation } from './initialization/BaselineView';
import { InitializationInterview } from './initialization/InitializationInterview';
import { InitializationOperations } from './initialization/InitializationOperations';
import { InitializationPolicy } from './initialization/InitializationPolicy';
import { PreparationEvidence } from './initialization/PreparationEvidence';
import {
  InitializationRequirementReceipt, PreparationRequirementPreview, usePreparationRequirement,
} from './initialization/PreparationRequirement';
import './initialization/preparation.css';

type Props = { snapshot: Snapshot; client: ApiClient; refresh: () => void; snapshotStale?: boolean };

export function ProjectInitialization(props: Props) {
  return <ProjectPreparation key={props.snapshot.project?.id ?? 'no-project'} {...props} />;
}

function ProjectPreparation({ snapshot, client, refresh, snapshotStale = false }: Props) {
  const action = useAction(refresh);
  const project = snapshot.project;
  const current = snapshot.initialization ?? null;
  const selected = usePreparationRequirement(snapshot.requirements ?? [], client, snapshotStale);
  const verified = !snapshotStale && snapshot.initialization_source_verified === true;
  const source = current?.source_requirement;
  const answerScope = source ? `${project?.id}:${source.scope_digest}:${source.id}:${source.content_revision}` : project?.id ?? '';
  const canReview = !selected.requested && (!current?.source_requirement || verified);
  return (
    <div className="preparation-page">
      <SectionTitle title="项目准备" />
      <Feedback {...action} />
      {!project ? <p>请先建立项目，再准备共享约定。</p> : (
        <>
          <PreparationRequirementPreview selection={selected} />
          <InitializationOperations project={project} current={current} client={client} action={action}
            sourceSelected={!!selected.requested} sourceReference={selected.reference} onClearSource={selected.clear} />
          {current?.source_requirement && <InitializationRequirementReceipt source={current.source_requirement}
            verified={verified} confirmed={current.status === 'initialized'} />}
          {current && (
            <>
              <BaselineView current={current} />
              <AgreementRevision current={current} project={project} client={client} action={action} stale={snapshotStale} />
              {canReview && <InitializationInterview projectID={answerScope} current={current} client={client} action={action} />}
              <PreparationEvidence current={current} />
            </>
          )}
          <InitializationPolicy project={project} current={current} client={client} action={action} />
          {current && canReview && <InitializationConfirmation current={current} project={project} client={client} action={action} />}
        </>
      )}
    </div>
  );
}
