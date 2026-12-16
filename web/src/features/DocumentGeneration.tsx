import { useEffect, useRef, useState } from 'react';
import type { DocumentProposals, PlanningRun, Requirement, Snapshot } from '../api.generated';
import { type ApiClient, isWriteReceiptUnconfirmed, messageOf } from '../api/client';
import { forgetGeneration, matchesGeneration, observedGeneration, pendingGeneration, submitGeneration } from '../api/documentGeneration';
import { Feedback, Field } from '../components/ui';
import { readRequirementReference } from './initialization/PreparationRequirement';

export type GenerationSnapshot = Pick<Snapshot, 'project' | 'planning_document' | 'requirements' | 'automation' | 'planning_runs'>;

export function generationContext(snapshot: GenerationSnapshot, baselineVersion: number, baselineDigest: string) {
  const { project, planning_document: goal, automation } = snapshot;
  if (!project || !goal) return;
  const scope = {
    project_id: project.id, goal_version: goal.version, authorization_version: goal.authorization_version,
    automation_version: automation.version, baseline_version: baselineVersion, baseline_digest: baselineDigest,
  };
  const admitted = !project.paused && goal.status === 'admitted' && goal.version > 0 && goal.authorization_version > 0
    && goal.version === goal.approved_version && goal.version === goal.admitted_document_version
    && goal.authorization_version === goal.approved_authorization_version && goal.authorization_version === goal.admitted_authorization_version
    && !goal.missing_items?.length;
  const choices = admitted ? (snapshot.requirements ?? []).filter(r =>
    (!r.state || r.state === 'active') && goal.requirement_ids?.includes(r.id)) : [];
  const runs = (snapshot.planning_runs ?? []).filter(r => matchesGeneration(r, scope));
  if (!choices.length && !runs.length) return;
  const latest = runs.at(-1);
  const completed = runs.filter(r => r.state === 'succeeded' && r.tree_stopped && r.settled).at(-1);
  return { key: JSON.stringify(scope), scope, choices, runs, latest, completed, automation };
}

function keyOf(r: Requirement) {
  return JSON.stringify([r.id, r.version, r.content_revision ?? 1]);
}

function runStatus(run: PlanningRun) {
  switch (run.state) {
    case 'queued': return '已排队，等待 Leader 生成补充提案。';
    case 'running': return 'Leader 正在生成补充提案。';
    case 'cancel_requested': return '已请求停止，等待确认。';
    case 'stale': return '生成依据已变更，请重新核对来源。';
    case 'blocked': return '生成受阻，请核对规划记录。';
    case 'failed': return '生成失败，请核对规划记录。';
    case 'stopped': return '生成已停止。';
    case 'succeeded': return '尚未核对到本次生成的提案，请刷新提案。';
    default: return '生成状态未确认，请核对原规划记录，不要重复生成。';
  }
}

type Props = {
  client: ApiClient;
  context: NonNullable<ReturnType<typeof generationContext>>;
  data: DocumentProposals;
  readOnly: boolean;
};

export function DocumentGeneration({ client, context, data, readOnly }: Props) {
  const { scope, choices, runs, latest, completed, automation, key } = context;
  const [choice, setChoice] = useState('');
  const selected = choices.find(r => keyOf(r) === choice);
  const [submission, setSubmission] = useState(() => pendingGeneration(client, key));
  const [receiptID, setReceiptID] = useState('');
  const [error, setError] = useState('');
  const [checking, setChecking] = useState(false);
  const lookup = useRef<AbortController>(null);
  const alreadyPending = selected && data.proposals?.some(p => p.state === 'pending' && p.current
    && p.base_document_version === data.document_version
    && p.source.id === selected.id && p.source.content_revision === (selected.content_revision ?? 1));
  const binding = completed?.document_binding;
  const found = completed && binding && latest === completed && data.proposals?.some(p =>
    p.leader_run_id === completed.id && p.leader_generation === completed.generation && p.leader_attempt === completed.attempt
    && p.source.id === binding.source.id && p.source.content_revision === binding.source.content_revision
    && p.source.content_digest === binding.source.content_digest && p.source.scope_digest === binding.source.scope_digest
    && p.base_document_version === binding.base_document_version);
  const inFlight = latest && !found && !['failed', 'blocked', 'stopped', 'stale'].includes(latest.state);
  const locked = !!(readOnly || alreadyPending || inFlight || submission);
  const selectedKey = selected && keyOf(selected);
  useEffect(() => () => lookup.current?.abort(), [client, selectedKey, locked, data.document_version, latest?.id]);
  useEffect(() => {
    if (!submission) return;
    let disposed = false;
    void submission.reply.then(reply => {
      if (disposed) return;
      if ('id' in reply) {
        setReceiptID(reply.id);
      } else if (isWriteReceiptUnconfirmed(reply.failure)) {
        setError('生成请求回执未确认。请刷新中心状态核对，系统不会自动重发。');
      } else {
        forgetGeneration(client, key, submission);
        setSubmission(undefined);
        setError(messageOf(reply.failure));
      }
    });
    return () => { disposed = true; };
  }, [client, key, submission]);
  useEffect(() => {
    if (!submission || (!receiptID && !error) || !observedGeneration(submission, runs, receiptID)) return;
    forgetGeneration(client, key, submission);
    setSubmission(undefined);
    setReceiptID('');
    setError('');
    setChoice('');
  }, [client, key, submission, runs, receiptID, error]);

  async function generate() {
    if (!selected || locked || lookup.current) return;
    const controller = new AbortController();
    lookup.current = controller;
    setError('');
    setChecking(true);
    try {
      const source = await readRequirementReference(client, selected, controller.signal);
      if (controller.signal.aborted) return;
      setSubmission(submitGeneration(client, key, { ...scope, base_document_version: data.document_version, source }, runs));
    } catch {
      if (!controller.signal.aborted) setError('无法核对所选需求版本，请刷新后重新选择。');
    } finally {
      lookup.current = null;
      setChecking(false);
    }
  }

  return <>
    {choices.length > 0 && <div className="document-generation">
      <Field label="补充来源需求">
        <select value={selectedKey ?? ''} disabled={readOnly || checking || !!submission} onChange={e => { setChoice(e.target.value); setError(''); }}>
          <option value="">请选择目标内的一条需求</option>
          {choices.map(r => <option key={r.id} value={keyOf(r)}>{r.title} · v{r.content_revision ?? 1} · {r.id}</option>)}
        </select>
      </Field>
      <p className="muted">使用一次现有 Leader 规划额度（{automation.leader_tool} · {automation.leader_model}），只生成待审提案，不改动任务。</p>
      {selected && <p><a href={`#requirements?id=${encodeURIComponent(selected.id)}&revision=${selected.content_revision ?? 1}`}>核对所选需求原文</a></p>}
      {alreadyPending && <p role="status">这版需求已有待审提案，请先处理。</p>}
      <button type="button" className="secondary" disabled={!selected || locked || checking} onClick={() => void generate()}>生成补充提案</button>
    </div>}
    <Feedback error={error} />
    {submission && !error && <p role="status">{receiptID ? '已受理，等待中心更新规划记录。' : '正在提交生成请求…'}</p>}
    {latest && !found && !submission && <p role="status">{runStatus(latest)} <a href={'#planning?id=' + encodeURIComponent(latest.id)}>查看规划记录</a></p>}
  </>;
}
