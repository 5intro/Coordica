import { useEffect, useRef, useState } from 'react';
import type { WorkspacePage } from '../features/workspacePages';
import { routeEvent } from './useRouteField';

function hashFocus() { return new URLSearchParams(window.location.hash.split('?')[1] ?? '').get('id') ?? undefined; }
function hashPage<P extends WorkspacePage>(pages: readonly { id: P }[]): P | undefined {
  const hash = window.location.hash.replace(/^#\/?/, '').split('?')[0];
  return pages.find((item) => item.id === hash)?.id;
}

export function useWorkspaceRoute<P extends WorkspacePage>(pages: readonly { id: P }[], defaultPage: P, resetOnMount = false) {
  const [page, setPage] = useState<P>(() => resetOnMount ? defaultPage : hashPage(pages) ?? defaultPage);
  const [focusId, setFocusId] = useState<string | undefined>(() => !resetOnMount && hashPage(pages) ? hashFocus() : undefined);
  const [visited, setVisited] = useState<Set<P>>(() => new Set([resetOnMount ? defaultPage : hashPage(pages) ?? defaultPage]));
  const positions = useRef<Partial<Record<P, number>>>({});
  const currentPage = useRef(page);
  const locations = useRef<Partial<Record<P, string>>>({});
  if (!resetOnMount && locations.current[page] === undefined && hashPage(pages) === page) locations.current[page] = window.location.hash;
  useEffect(() => {
    let frame: number | undefined;
    function change() {
      if (frame !== undefined) cancelAnimationFrame(frame);
      const matched = hashPage(pages);
      const next = matched ?? defaultPage;
      if (matched) locations.current[next] = window.location.hash;
      currentPage.current = next;
      setPage(next); setFocusId(hashPage(pages) ? hashFocus() : undefined);
      setVisited((previous) => new Set([...previous, next]));
      frame = requestAnimationFrame(() => window.scrollTo({
        top: window.history.state?.scroll ?? (next === 'settings' ? 0 : positions.current[next] ?? 0), behavior: 'auto',
      }));
    }
    function remember() {
      positions.current[currentPage.current] = window.scrollY;
      window.history.replaceState({ ...window.history.state, scroll: window.scrollY }, '');
    }
    for (const event of ['hashchange', 'popstate', routeEvent]) window.addEventListener(event, change);
    window.addEventListener('scroll', remember, { passive: true });
    return () => {
      for (const event of ['hashchange', 'popstate', routeEvent]) window.removeEventListener(event, change);
      window.removeEventListener('scroll', remember);
      if (frame !== undefined) cancelAnimationFrame(frame);
    };
  }, [pages, defaultPage]);
  function navigate(next: P, id?: string) {
    if (!pages.some(entry => entry.id === next)) return;
    positions.current[page] = window.scrollY;
    window.history.replaceState({ ...window.history.state, scroll: window.scrollY }, '');
    const hash = id === undefined && locations.current[next] ? locations.current[next]! : `#${next}${id ? `?id=${encodeURIComponent(id)}` : ''}`;
    if (window.location.hash !== hash) {
      const scroll = next === 'settings' && id ? 0 : positions.current[next] ?? 0;
      window.history.pushState({ scroll }, '', hash);
    }
    // The dock can be clicked before the first passive route listener mounts.
    // Apply local navigation immediately; the event still restores URL fields
    // and scroll through the same shell path used by browser history.
    currentPage.current = next;
    locations.current[next] = hash;
    setPage(next); setFocusId(hashPage(pages) ? hashFocus() : undefined);
    setVisited((previous) => new Set([...previous, next]));
    window.dispatchEvent(new Event(routeEvent));
  }
  return { page, focusId, visited, navigate };
}
