import { followActivity } from './leaderActivity';
import { PlanningAnswers } from './planningAnswers';
import { initializationReply } from './initialization';
import { InitializationAnswers } from './initializationAnswers';
import { InitializationPolicies } from './initializationPolicies';
import { AcceptanceSignoffActions } from './acceptanceSignoffs';
import { WorkNotes } from './workNotes';
import type { Snapshot, Problem, ScopePathIssue, ConversationInput, Initialization } from '../api.generated';

export type PendingConsultation = { kind: 'consult' | 'propose'; body: ConversationInput; key: string };

export class ApiError extends Error {
  constructor(public readonly code: string, message: string, public readonly status: number = 0, public readonly scopeIssue?: ScopePathIssue) {
    super(message);
    this.name = 'ApiError';
  }
}

export function isWriteReceiptUnconfirmed(error: unknown): boolean {
  return !(error instanceof ApiError) || error.status === 0 || error.status >= 500 || error.code === 'invalid_response';
}

export class ApiClient {
  readonly workNotes = new WorkNotes();
  readonly acceptanceSignoffs = new AcceptanceSignoffActions();
  readonly planningAnswers = new PlanningAnswers();
  readonly initializationAnswers = new InitializationAnswers();
  readonly initializationPolicies = new InitializationPolicies();
  private readonly uncertainWrites = new Map<string, string>();
  // Private prose lives only in this credential/session's memory. Project IDs
  // isolate envelopes; route remounts reuse the same ApiClient instance.
  private readonly pendingConsultations = new Map<string, PendingConsultation>();
  private readonly consultationListeners = new Set<() => void>();
  constructor(private readonly token: string) {}

  pendingConsultation(projectID: string): PendingConsultation | undefined { return this.pendingConsultations.get(projectID); }
  subscribeConsultations = (listener: () => void) => {
    this.consultationListeners.add(listener);
    return () => { this.consultationListeners.delete(listener); };
  };
  keepConsultation(projectID: string, pending: PendingConsultation) {
    this.pendingConsultations.set(projectID, pending);
    this.consultationListeners.forEach((listener) => listener());
  }
  confirmConsultation(projectID: string, key: string) {
    if (this.pendingConsultations.get(projectID)?.key === key) {
      this.pendingConsultations.delete(projectID);
      this.consultationListeners.forEach((listener) => listener());
    }
  }

  private async request<T>(path: string, init: RequestInit = {}): Promise<T> {
    const controller = new AbortController();
    const abort = () => controller.abort();
    if (init.signal?.aborted) controller.abort();
    else init.signal?.addEventListener('abort', abort, { once: true });
    const timeout = setTimeout(abort, 30000);
    try {
      const response = await fetch(`/api/v1${path}`, {
        ...init,
        signal: controller.signal,
        headers: {
          Accept: 'application/json',
          ...(this.token ? { Authorization: `Bearer ${this.token}` } : {}),
          ...init.headers,
        },
      });
      let body: unknown;
      try { body = await response.json(); } catch (error) {
        if (controller.signal.aborted) throw error;
        throw new ApiError('invalid_response', '中心未返回有效的 JSON 响应。', response.status);
      }
      if (!response.ok) {
        const problem = body as Partial<Problem> | null;
        throw new ApiError(
          typeof problem?.code === 'string' ? problem.code : 'request_failed',
          typeof problem?.message === 'string' ? problem.message : `请求失败（HTTP ${response.status}）`,
          response.status,
          problem?.scope_issue ?? undefined,
        );
      }
      return body as T;
    } catch (error) {
      if (error instanceof ApiError || init.signal?.aborted) throw error;
      throw new ApiError('network_error', '无法连接中心。保留上次状态，请检查连接后刷新。');
    } finally {
      clearTimeout(timeout);
      init.signal?.removeEventListener('abort', abort);
    }
  }

  read<T>(path: string, signal?: AbortSignal): Promise<T> { return this.request<T>(path, { signal }); }

  query<T>(path: string, body: unknown, signal?: AbortSignal): Promise<T> {
    return this.request<T>(path, { method: 'POST', body: JSON.stringify(body), headers: { 'Content-Type': 'application/json' }, signal });
  }

  async snapshot(signal?: AbortSignal): Promise<Snapshot> {
    const snapshot = await this.request<Snapshot>('/state', { signal });
    if (!snapshot || snapshot.api_version !== 'v1' || !('project' in snapshot)
      || !(['requirements', 'tasks', 'runs', 'candidates', 'nodes', 'events'] as const)
        .every((key) => snapshot[key] === null || Array.isArray(snapshot[key]))) {
      throw new ApiError('incompatible_response', '中心契约不兼容，请更新工作台。');
    }
    if (snapshot.initialization != null) {
      const initialization = initializationReply(snapshot.initialization);
      if (!initialization) throw new ApiError('incompatible_response', '初始化契约不兼容，请更新中心与工作台。');
      return { ...snapshot, initialization };
    }
    return snapshot;
  }

  async write<T>(path: string, body: unknown, idempotencyKey?: string, headers: Record<string, string> = {},
    validReceipt?: (value: T) => boolean, retryScope = ''): Promise<T> {
    const serialized = JSON.stringify(body);
    // A loopback client can see a different paired node at the same URL.
    const fingerprint = `${path}\n${JSON.stringify(retryScope)}\n${serialized}`;
    const key = idempotencyKey ?? this.uncertainWrites.get(fingerprint) ?? crypto.randomUUID();
    try {
      const result = await this.request<T>(path, {
        method: 'POST',
        headers: { ...headers, 'Content-Type': 'application/json', 'Idempotency-Key': key },
        body: serialized,
      });
      if (validReceipt && !validReceipt(result)) throw new ApiError('invalid_response', '中心回执与提交内容不符。');
      this.uncertainWrites.delete(fingerprint);
      return result;
    } catch (error) {
      // An absent/malformed receipt does not mean the operation failed. A manual
      // retry of the exact request reuses its key instead of creating a duplicate.
      if (isWriteReceiptUnconfirmed(error)) {
        this.uncertainWrites.set(fingerprint, key);
      } else { this.uncertainWrites.delete(fingerprint); }
      throw error;
    }
  }

  async initialization(signal?: AbortSignal): Promise<Initialization> {
    const value = initializationReply(await this.read<unknown>('/initialization', signal));
    if (!value) throw new ApiError('incompatible_response', '初始化契约不兼容。');
    return value;
  }

  followLeader(after: number, signal: AbortSignal, receive: Parameters<typeof followActivity>[3]) {
    return followActivity(this.token, after, signal, receive);
  }

  export(): Promise<Snapshot> { return this.request<Snapshot>('/export'); }
}

export function messageOf(error: unknown): string {
  return error instanceof Error ? error.message : '操作失败，请查看中心状态。';
}
