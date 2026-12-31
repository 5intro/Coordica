import { useEffect, useRef, useState, type ReactNode } from 'react';
import { Empty } from '../components/ui';
import { PoolInspection } from '../components/material/PoolInspection';
import { Icon } from '../components/material/icons';

export type RunnerItem = { id: string; title: string; meta: string; detail: ReactNode };

type Props = {
  items: RunnerItem[];
  focus?: string;
  note: string;
  empty: string;
  actions?: ReactNode;
};

// The selected evidence belongs to an exact record, even after a poll reorders
// same-title tasks. A removed selection must not transfer to its neighbour.
export function RunnerPool({ items, focus, note, empty, actions }: Props) {
  const [selected, setSelected] = useState<string | undefined>(focus ?? items[0]?.id);
  const [search, setSearch] = useState('');
  function matching(text: string) {
    const query = text.trim().toLocaleLowerCase();
    return query ? items.filter(item => [item.title, item.meta, item.id].join(' ').toLocaleLowerCase().includes(query)) : items;
  }
  const shown = matching(search);
  const current = selected ? shown.find(item => item.id === selected) : shown[0];
  const activeRow = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!selected && current) setSelected(current.id);
    activeRow.current?.scrollIntoView?.({ block: 'nearest' });
  }, [selected, current?.id]);

  return <section className="runner-pool">
    <header>
      <span>{note}</span>
      <div className="actions">{actions}</div>
    </header>
    {!items.length ? <div className="panel"><Empty title={empty} /></div> : <div className="runner-split">
      <div className="runner-list">
        <div className="runner-filter">
          <input aria-label="筛选本机记录" type="search" placeholder="搜索标题、状态或 ID" value={search}
            onChange={event => { setSearch(event.target.value); setSelected(matching(event.target.value)[0]?.id); }} />
          <span>{shown.length} / {items.length}</span>
        </div>
        <div className="runner-rows">
          {shown.map(item => <button key={item.id} className="runner-pick" aria-pressed={current?.id === item.id}
            ref={current?.id === item.id ? activeRow : undefined} onClick={() => setSelected(item.id)}>
            <strong>{item.title}</strong><small>{item.meta}</small><Icon name="chevron" size={15} />
          </button>)}
          {!shown.length && <Empty title="没有匹配的记录" />}
        </div>
      </div>
      <PoolInspection title="本机记录详情">
        <article key={current?.id} className="panel runner-detail">
          {current ? current.detail : <Empty title={shown.length ? '所选记录已不可用，请重新选择' : '请调整搜索条件'} />}
        </article>
      </PoolInspection>
    </div>}
  </section>;
}
