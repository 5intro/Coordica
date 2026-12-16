import type { DocumentGenerationRequest, PlanningRun } from '../api.generated';
import type { ApiClient } from './client';

export type GenerationScope = Omit<DocumentGenerationRequest, 'source' | 'base_document_version'>;

export function matchesGeneration(run: PlanningRun, scope: GenerationScope) {
  return run?.purpose === 'document_proposal' && typeof run.id === 'string' && !!run.id && run.document_version === scope.goal_version
    && run.authorization_version === scope.authorization_version && run.automation_version === scope.automation_version
    && run.baseline_version === scope.baseline_version && run.baseline_digest === scope.baseline_digest;
}

function matchesSource(run: PlanningRun, request: DocumentGenerationRequest) {
  const binding = run.document_binding;
  return matchesGeneration(run, request) && binding?.base_document_version === request.base_document_version
    && binding.source?.id === request.source.id && binding.source.content_revision === request.source.revision
    && /^[0-9a-f]{64}$/.test(binding.source.content_digest) && /^[0-9a-f]{64}$/.test(binding.source.scope_digest);
}

type Submission = {
  request: DocumentGenerationRequest;
  prior: Set<string>;
  reply: Promise<{ id: string } | { failure: unknown }>;
};
// Retain the exact outstanding request across route changes, only for this client.
// Never infer its result from an older run of the same requirement.
const pending = new WeakMap<ApiClient, Map<string, Submission>>();

export function pendingGeneration(client: ApiClient, scope: string) {
  return pending.get(client)?.get(scope);
}

export function submitGeneration(client: ApiClient, scope: string, request: DocumentGenerationRequest, runs: PlanningRun[]) {
  const requests = pending.get(client) ?? new Map<string, Submission>();
  const existing = requests.get(scope);
  if (existing) return existing;
  const prior = new Set(runs.map(r => r.id));
  // A lost receipt can be reconciled from the run list without another POST.
  // Only a new Owner action after that reconciliation may start a fresh request.
  const reply = client.write<PlanningRun>('/documents/proposals/generate', request, crypto.randomUUID(), {}, run =>
    run?.state === 'queued' && !prior.has(run.id) && matchesSource(run, request))
    .then(run => ({ id: run.id }), (failure: unknown) => ({ failure }));
  const submission = { request, prior, reply };
  requests.set(scope, submission);
  pending.set(client, requests);
  return submission;
}

export function observedGeneration(submission: Submission, runs: PlanningRun[], id?: string) {
  return runs.some(r => !submission.prior.has(r.id) && (!id || id === r.id) && matchesSource(r, submission.request));
}

export function forgetGeneration(client: ApiClient, scope: string, submission: Submission) {
  const requests = pending.get(client);
  if (requests?.get(scope) === submission) requests.delete(scope);
}
