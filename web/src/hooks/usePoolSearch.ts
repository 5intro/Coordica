import { useEffect, useRef } from 'react';
import type { ChangeEvent, KeyboardEvent } from 'react';
import { useRouteField } from './useRouteField';

export function usePoolSearch(page: 'requirements' | 'tasks') {
  const [query, setQuery] = useRouteField(page, 'query');
  const editingHash = useRef<string | null>(null);

  function finishEditing() { editingHash.current = null; }

  useEffect(() => {
    window.addEventListener('popstate', finishEditing);
    window.addEventListener('hashchange', finishEditing);
    return () => {
      window.removeEventListener('popstate', finishEditing);
      window.removeEventListener('hashchange', finishEditing);
    };
  }, []);

  return {
    value: query,
    onChange(event: ChangeEvent<HTMLInputElement>) {
      const next = event.currentTarget.value;
      if (next === query) return;
      // One edit gets one history entry. Preserve the filter or selection below it.
      setQuery(next, [], editingHash.current === window.location.hash ? 'replace' : 'push');
      editingHash.current = window.location.hash;
    },
    onBlur: finishEditing,
    onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
      if (event.key === 'Enter' && !event.nativeEvent.isComposing) finishEditing();
    },
  };
}
