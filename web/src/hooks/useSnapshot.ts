import { useCallback, useEffect, useRef, useState } from 'react';
import { messageOf } from '../api/client';

export function useSnapshot<T>(client: { snapshot(signal?: AbortSignal): Promise<T> }, interval = 3000,
  discardOnError?: (failure: unknown) => boolean) {
  const [snapshot, setSnapshot] = useState<T>();
  const [failure, setFailure] = useState<{ cause: unknown }>();
  const [updatedAt, setUpdatedAt] = useState<Date>();
  const [receivedAt, setReceivedAt] = useState<number>();
  const [loading, setLoading] = useState(true);
  const [refreshVersion, setRefreshVersion] = useState(0);
  const generation = useRef(0);
  const refresh = useCallback(() => setRefreshVersion((v) => v + 1), []);

  useEffect(() => {
    const current = ++generation.current;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    let disposed = false;
    async function poll() {
      try {
        const next = await client.snapshot(controller.signal);
        if (disposed || current !== generation.current) return;
        setSnapshot(next);
        setUpdatedAt(new Date());
        setReceivedAt(performance.now());
        setFailure(undefined);
      } catch (failure) {
        if (disposed || current !== generation.current) return;
        if (discardOnError?.(failure)) {
          setSnapshot(undefined);
          setUpdatedAt(undefined);
          setReceivedAt(undefined);
        }
        setFailure({ cause: failure });
      } finally {
        if (!disposed && current === generation.current) {
          setLoading(false);
          timer = setTimeout(poll, interval);
        }
      }
    }
    void poll();
    return () => { disposed = true; controller.abort(); clearTimeout(timer); };
  }, [client, refreshVersion, interval, discardOnError]);

  return { snapshot, error: failure ? messageOf(failure.cause) : '', cause: failure?.cause, updatedAt, receivedAt, loading, refresh, refreshVersion };
}
