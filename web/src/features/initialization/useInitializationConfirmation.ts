import { useEffect, useState } from 'react';
import { ApiError, type ApiClient } from '../../api/client';
import type { Event, Snapshot } from '../../api.generated';

export type ConfirmationSnapshot = Pick<Snapshot, 'project' | 'initialization' | 'events'>;

export function confirmedInitialization(current: ConfirmationSnapshot['initialization']) {
  if (current?.status === 'initialized' && current.version > 0 && current.version === current.approved_version
    && /^[a-f0-9]{64}$/.test(current.approved_digest) && current.approved_digest === current.digest
    && current.approved_baseline) {
    return { version: current.version, digest: current.approved_digest, baseline: current.approved_baseline };
  }
}

function matchesConfirmation(event: Event | undefined, project: string, digest: string): event is Event {
  return !!event && event.kind === 'initialization.confirmed' && event.object_id === project && event.detail === digest
    && Number.isSafeInteger(event.sequence) && event.sequence > 0;
}

type ConfirmationRead = { event?: Event; message?: string };

export function useInitializationConfirmation(snapshot: ConfirmationSnapshot, client: ApiClient,
  allowRead: boolean): ConfirmationRead {
  const approved = confirmedInitialization(snapshot.initialization);
  const project = snapshot.project?.id ?? '';
  const digest = approved?.digest ?? '';
  const recent = approved && project
    ? snapshot.events?.find((event) => matchesConfirmation(event, project, digest)) : undefined;
  const path = allowRead && !recent && project && approved ? '/initialization/confirmation?' + new URLSearchParams({
    project, version: String(approved.version), digest,
  }).toString() : '';
  const [result, setResult] = useState<ConfirmationRead & { path: string; client: ApiClient }>();

  useEffect(() => {
    if (!path) return;
    const controller = new AbortController();
    const missing = '未找到此版本的确认记录。';
    const unavailable = '暂时无法读取此版本的确认记录。';
    void client.read<Event>(path, controller.signal).then((event) => {
      if (!controller.signal.aborted) {
        setResult(matchesConfirmation(event, project, digest) ? { path, client, event } : { path, client, message: unavailable });
      }
    }).catch((error) => {
      if (!controller.signal.aborted) {
        setResult({ path, client, message: error instanceof ApiError && error.code === 'not_found' ? missing : unavailable });
      }
    });
    return () => controller.abort();
  }, [client, path, project, digest]);

  if (recent) return { event: recent };
  if (path && result?.path === path && result.client === client) return result;
  return { message: path ? '正在读取此版本的确认记录…' : '暂时无法读取此版本的确认记录。' };
}
