import type { Snapshot } from '../../api.generated';
import { ApiClient } from '../../api/client';
import { reasonLabel } from '../../components/ui';
import { useAction } from '../../hooks/useAction';
import { InitializationInterview } from '../initialization/InitializationInterview';
import { PlanningQuestions } from './PlanningQuestions';
import { blockRecords, decisionRecords, isOperationalDecision } from '../management';
import { repairReasonLabel } from '../repairDecisionModel';

export function LeaderQuestions({ snapshot, client, refresh }: { snapshot: Snapshot; client: ApiClient; refresh: () => void }) {
  const action = useAction(refresh);
  const blocks = decisionRecords(snapshot);
  const operational = blockRecords(snapshot).filter(b=>b.decision&&isOperationalDecision(b.decision));
  const initialization = snapshot.initialization;
  const needsInterview = initialization && ['interview', 'awaiting_owner'].includes(initialization.status);
  const pendingAnswer = client.initializationAnswers.read(snapshot.project?.id ?? '')?.pending;
  return (
    <div className="leader-inbox">
      {snapshot.project && initialization && (needsInterview || pendingAnswer) && (
        <InitializationInterview projectID={snapshot.project.id} current={initialization} client={client} action={action} />
      )}
      <PlanningQuestions snapshot={snapshot} client={client} refresh={refresh} />
      <section className="panel" aria-labelledby="leader-decisions-title">
        <header className="leader-section-header"><h2 id="leader-decisions-title">需要人决定</h2><span>{blocks.length}</span></header>
        {blocks.length ? blocks.slice(0, 20).map((block) => (
          <article className="leader-question-card" key={block.id}>
            <strong>{block.repairDecision?.question || (block.repairDecision ? repairReasonLabel(block.repairDecision.reason) : block.decision?.brief?.question || (reasonLabel(block.reason) === block.reason ? '需要确认' : reasonLabel(block.reason)))}</strong>
            <p>{block.task?.title || ({ planning: '目标规划', initialization: '项目准备', scope_request: '范围申请' }[block.source] ?? '开发事项')}</p>
            {(block.repairDecision?.message || block.evidence) && <p className="preserve-lines">{block.repairDecision?.message || block.evidence}</p>}
            <a className="text-button" href={`#blocks?id=${encodeURIComponent(block.id)}`}>查看并处理</a>
          </article>
        )) : <p className="muted">暂无待处理的决策。</p>}
        {blocks.length > 20 && <a className="text-button" href="#blocks">查看其余事项</a>}
      </section>
      {!!operational.length && <section className="panel"><h2>执行核对（非决策）</h2>{operational.map(b=><p key={b.id}><a href={b.decision?.source_kind === "planning_run" ? `#planning?id=${encodeURIComponent(b.target)}` : `#blocks?id=${encodeURIComponent(b.id)}`}>核对原执行 →</a></p>)}</section>}
    </div>
  );
}
