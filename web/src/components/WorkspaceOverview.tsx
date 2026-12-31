import type { ReactNode } from 'react';
import { PoolRow } from './material/PoolRow';
import { Icon, type IconName } from './material/icons';

export type OverviewPool<P, E> = {
  icon: IconName; title: string; page: P; entries: E[]; empty: string; hint: string;
  /** Scoped receipts may have more visible records than preview rows. */
  count?: number | string; countLabel?: string;
};

export function WorkspaceOverviewPools<P extends string, E>({ pools, stale, row, open, storageKey }: {
  pools: OverviewPool<P,E>[]; stale: boolean;
  row: (entry: E) => ReactNode; open: (page: P, title: string) => ReactNode;
  storageKey?: string;
}) {
  return <div className="overview-pools">{[pools.slice(0,2),pools.slice(2)].map((pair,rowIndex) =>
    <PoolRow key={rowIndex} row={rowIndex} count={Math.max(0,...pair.map(pool=>pool.entries.length))} storageKey={storageKey}>
      {pair.map(pool=><section className="overview-pool-group" key={pool.page} data-pool={pool.page} aria-label={pool.title}>
        <header><h2><Icon name={pool.icon} size={17}/>{open(pool.page,pool.title)}
          <span aria-label={pool.countLabel ?? `${pool.title}活动总数`}>{pool.count ?? pool.entries.length}</span>
        </h2></header>
        <div className="overview-pool pool-well">{pool.entries.length ? <ul>{pool.entries.map(row)}</ul> :
          <div className="overview-pool-empty"><Icon name={pool.icon} size={22}/>
            <span>{stale ? '上次没有记录，待核对' : pool.empty}</span>{!stale && <small>{pool.hint}</small>}
          </div>}</div>
      </section>)}
    </PoolRow>)}</div>;
}
