import type { NodeSnapshot } from '../api.generated';
import { ApiClient, ApiError } from './client';
import { runnerAllows } from './workspaceAccess';

type Summary = {
  repository_id: number; number: number; url: string; title: string;
  head: string; base: string; head_branch: string; base_branch: string;
  author_id: number; state: string; draft: boolean; updated_at: string;
};
export type RunnerPRCard = {
  id: string; node_id: string; summary: Summary; task_id?: string;
  last_attempt?: string; last_success?: string; next_check?: string;
  viewer_current?: boolean; failure_code?: string; attempts: number; observation_head?: string; observation_base?: string;
  observation?: {
    reviews: { id: number; author_id: number; state: string; commit?: string }[] | null;
    comments: { id: number; thread_id: number; author_id: number; kind: string }[] | null;
    checks: { id: number; app_id: number; state: string }[] | null;
    viewer_account_id?: number; legacy_statuses: number; changed_files: number;
  };
};
export type RunnerPRStatus = {
  node_id: string; project_id: string; enabled: boolean;
  project_paused: boolean; cards: RunnerPRCard[];
};
const nonempty = (v: unknown): v is string => typeof v === 'string' && !!v.trim();
const count = (v: unknown): v is number => typeof v === 'number' && Number.isSafeInteger(v) && v >= 0;
const positive = (v: unknown): v is number => count(v) && v > 0;
const commit = (v: unknown) => typeof v === 'string' && /^(?:[0-9a-f]{40}|[0-9a-f]{64})$/.test(v);
const optionalText = (v: unknown) => v === undefined || typeof v === 'string';
const stamp = (v: unknown) => typeof v === 'string' && Number.isFinite(Date.parse(v));
const optionalStamp = (v: unknown) => v === undefined || stamp(v);
const list = <T,>(v: T[] | null | undefined): T[] | undefined => v === null ? [] : Array.isArray(v) ? v : undefined;

export function runnerPRScope(snapshot: NodeSnapshot): string | undefined {
  // Legacy snapshots have no verified project ID. Never use Owner endpoints.
  return runnerAllows(snapshot, 'read_own_receipts') ? snapshot.workspace_access?.project_id || undefined : undefined;
}
export function validRunnerPRStatus(value: RunnerPRStatus, node: string, project: string): boolean {
  if (!value || value.node_id !== node || value.project_id !== project || !node || !project ||
      typeof value.enabled !== 'boolean' || typeof value.project_paused !== 'boolean' || !Array.isArray(value.cards)) return false;
  const ids = new Set<string>(), prs = new Set<string>();
  return value.cards.every(c => {
    const s = c?.summary;
    if (!c || !nonempty(c.id) || ids.has(c.id) || c.node_id !== node || !s || !positive(s.repository_id) ||
        !positive(s.number) || typeof s.url !== 'string' || typeof s.title !== 'string' || !commit(s.head) || !commit(s.base) ||
        !nonempty(s.base_branch) || !nonempty(s.head_branch) || !count(s.author_id) || !nonempty(s.state) ||
        typeof s.draft !== 'boolean' || !stamp(s.updated_at) || !optionalText(c.task_id) || !optionalText(c.failure_code) ||
        (c.viewer_current !== undefined && typeof c.viewer_current !== "boolean") || !count(c.attempts) || !optionalStamp(c.last_attempt) || !optionalStamp(c.last_success) || !optionalStamp(c.next_check) ||
        (c.observation_head !== undefined && !commit(c.observation_head)) || (c.observation_base !== undefined && !commit(c.observation_base))) return false;
    const key = s.repository_id + ':' + s.number;
    if (prs.has(key)) return false;
    prs.add(key); ids.add(c.id);
    if (!c.observation) return true;
    const o = c.observation;
    if (!commit(c.observation_head) || !commit(c.observation_base) || (o.viewer_account_id !== undefined && !positive(o.viewer_account_id)) || !count(o.changed_files) || !count(o.legacy_statuses)) return false;
    const reviews = list(o.reviews), comments = list(o.comments), checks = list(o.checks);
    return !!reviews && !!comments && !!checks &&
      reviews.every(r => r && positive(r.id) && count(r.author_id) && nonempty(r.state) && (r.commit === undefined || commit(r.commit))) &&
      comments.every(c => c && positive(c.id) && count(c.thread_id) && count(c.author_id) && nonempty(c.kind)) &&
      checks.every(c => c && count(c.id) && count(c.app_id) && nonempty(c.state));
  });
}
export async function readRunnerPRStatus(node: string, project: string, signal?: AbortSignal): Promise<RunnerPRStatus> {
  const value = await new ApiClient('').read<RunnerPRStatus>('/local/pr-inspection/status', signal);
  if (!validRunnerPRStatus(value, node, project)) throw new ApiError('incompatible_response', '本机巡检身份或数据契约不匹配。');
  return value;
}
