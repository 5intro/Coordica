import type { DocumentProposal, DocumentProposalDecisionRequest, DocumentProposals } from '../api.generated';
import { ApiError, type ApiClient } from './client';

const path = '/documents/proposals';
// Navigating away does not cancel a write. A remounted view in the same
// project must reconcile after that request settles, never from an earlier GET.
const decisions = new WeakMap<ApiClient, Map<string, Promise<DocumentProposal>>>();
const digest = (value: string) => typeof value === 'string' && /^[a-f0-9]{64}$/.test(value);
const version = (value: number) => Number.isSafeInteger(value) && value > 0;

function validProposal(p: DocumentProposal, projectID: string) {
  if (!p?.id || p.project_id !== projectID || !version(p.version) || !digest(p.digest)
    || !p.source?.id || !version(p.source.content_revision) || !digest(p.source.content_digest) || !digest(p.source.scope_digest)
    || !version(p.leader_generation) || !version(p.goal_version) || !version(p.authorization_version)
    || !Number.isSafeInteger(p.leader_attempt) || p.leader_attempt < 0
    || !version(p.baseline_version) || !digest(p.baseline_digest)
    || !Number.isSafeInteger(p.base_document_version) || p.base_document_version < 0
    || ![p.id, p.source.id, p.leader_run_id, p.title, p.body, p.reason, p.impact].every(value => typeof value === 'string' && value.trim())) return false;
  if (p.state === 'pending') return !p.decision && typeof p.current === 'boolean';
  const d = p.decision;
  if (typeof d?.actor_id !== 'string' || !d.actor_id.trim() || typeof d.decided_at !== 'string' || !Number.isFinite(Date.parse(d.decided_at))) return false;
  return p.state === 'accepted' ? d.action === 'accept' && d.document_version === p.base_document_version + 1
    : p.state === 'returned' && d.action === 'return' && d.document_version === 0;
}

export async function readDocumentProposals(client: ApiClient, projectID: string, signal: AbortSignal) {
  const writing = decisions.get(client)?.get(projectID);
  if (writing) {
    await writing.catch(() => undefined);
    signal.throwIfAborted();
  }
  const result = await client.read<DocumentProposals>(path, signal);
  if (result?.project_id !== projectID || !Number.isSafeInteger(result.document_version) || result.document_version < 0
    || !(result.proposals === null || Array.isArray(result.proposals))
    || result.proposals?.some(p =>
      !validProposal(p, projectID) || (p.decision?.document_version ?? 0) > result.document_version)
    || (result.proposals && new Set(result.proposals.map(p => p.id)).size !== result.proposals.length)) {
    throw new ApiError('invalid_response', '无法核对当前项目的文档补充记录。');
  }
  return result;
}

export type ProposalAction = 'accept' | 'return';

export async function decideDocumentProposal(client: ApiClient, proposal: DocumentProposal, action: ProposalAction) {
  const pending = decisions.get(client) ?? new Map<string, Promise<DocumentProposal>>();
  if (pending.has(proposal.project_id)) throw new ApiError('conflict', '请等待上次决定的回执。');
  const request: DocumentProposalDecisionRequest = {
    project_id: proposal.project_id, proposal_id: proposal.id, expected_version: proposal.version, digest: proposal.digest, action,
  };
  const write = client.write<DocumentProposal>(path + '/decide', request, undefined, {}, receipt =>
    validProposal(receipt, proposal.project_id) && receipt.id === proposal.id && receipt.version === proposal.version + 1
    && receipt.digest === proposal.digest && receipt.decision?.action === action
    && receipt.base_document_version === proposal.base_document_version && receipt.baseline_digest === proposal.baseline_digest
    && receipt.baseline_version === proposal.baseline_version && receipt.leader_run_id === proposal.leader_run_id
    && receipt.leader_generation === proposal.leader_generation && receipt.leader_attempt === proposal.leader_attempt
    && receipt.goal_version === proposal.goal_version && receipt.authorization_version === proposal.authorization_version
    && receipt.source.scope_digest === proposal.source.scope_digest
    && receipt.source.id === proposal.source.id && receipt.source.content_revision === proposal.source.content_revision
    && receipt.source.content_digest === proposal.source.content_digest);
  pending.set(proposal.project_id, write);
  decisions.set(client, pending);
  try {
    return await write;
  } finally {
    pending.delete(proposal.project_id);
  }
}
