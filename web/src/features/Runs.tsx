import { RunDeliveryOutcome, runDeliveryLabel } from './DeliveryOutcome';
import { dshDiscoveryLabel, dshSourceLabel, type DSHDiscoveryCapability } from './DSHDiscovery';
import { useEffect, useRef, useState } from 'react';
import type { Run, Snapshot } from '../api.generated';
import { ApiClient } from '../api/client';
import { Empty, Feedback, SectionTitle, Status, roleLabel, platformLabel, duration, time } from '../components/ui';
import { NodeManagement, RevokeNode } from './NodeManagement';
import { StopConfirmationForm } from './Recovery';
import { executionFailureHint, runDetailState } from './taskState';
import { currentWork, detectedHarness } from './management';

export function Runs({ snapshot, client, refresh, initialId }: { snapshot: Snapshot; client: ApiClient; refresh: () => void; initialId?: string }) {
  const selectedRow = useRef<HTMLTableRowElement>(null);
  const selectedDetails = useRef<HTMLElement>(null);
  const [notice, setNotice] = useState('');
  const [stopDraft, setStopDraft] = useState<Run>();
  const nodes = snapshot.nodes ?? [];
  const runs = [...(snapshot.runs ?? [])].sort((a, b) => b.started_at.localeCompare(a.started_at));
  const listedNodes = nodes.filter((node) => !node.revoked || runs.some((run) => run.node_id === node.id && currentWork(run)));
  const target = runs.find((run) => run.id === initialId);
  useEffect(() => {
    selectedRow.current?.scrollIntoView?.({ block: 'center', inline: 'nearest' });
    selectedDetails.current?.focus({ preventScroll: true });
  }, [target?.id]);
  return <><SectionTitle title="运行与节点" />
    {initialId && !target && <p className="hold" role="status">此 Run 未出现在当前记录中。</p>}
    <NodeManagement client={client} refresh={refresh} /><Feedback notice={notice} />{stopDraft && <StopConfirmationForm run={stopDraft} client={client} refresh={refresh} onRecorded={() => setNotice('已记录停止证据，恢复结果以中心状态为准。')} onClose={() => setStopDraft(undefined)} />}<div className="node-grid">{listedNodes.map((node) => <article className={`panel node-panel ${node.revoked ? 'revoked' : ''}`} key={node.id}><div className="subheading"><h2>{node.name}</h2><span className={`status ${node.revoked ? 'red' : 'neutral'}`}>{node.revoked ? '已撤销' : platformLabel(node.platform)}</span></div><p className="muted">容量 {node.capacity} · 最后心跳 {time(node.last_seen)}</p><div className="capabilities">{(node.capabilities ?? []).filter(detectedHarness).map((capability) => <div key={capability.tool}><strong>{capability.tool}</strong><code>{capability.version || '版本未知'}</code><span className={capability.available ? 'available' : 'muted'}>{capability.available ? '版本探测通过' : '不可用'}</span><small>{capability.protocol || '协议未报告'} · {capability.structured && capability.cancel ? '可受管执行' : '执行能力不足'} · {capability.review ? '支持独立评审' : '未声明评审'}</small>{capability.tool === 'dsh' ? <small>上次发现：{dshDiscoveryLabel((capability as DSHDiscoveryCapability).discovery_code)} · 来源 {dshSourceLabel((capability as DSHDiscoveryCapability).executable_source)}</small> : <small>{capability.detail}</small>}</div>)}</div>{!(node.capabilities ?? []).some(detectedHarness) && <p className="muted">尚未探测到已安装工具。</p>}<div className="node-footer"><details><summary>技术详情</summary><code>{node.id}</code></details><RevokeNode node={node} client={client} refresh={refresh} /></div></article>)}</div>{!listedNodes.length && <div className="panel"><Empty title="还没有执行节点">创建配对码，让 Runner 主动接入中心。</Empty></div>}<section className="panel run-history owner-run-history">
      <div className="subheading"><h2>执行活动</h2><span className="count">{runs.length} 个 Run</span></div>
      {runs.length ? <div className="table-scroll"><table role="table" aria-label="执行活动">
        <thead role="rowgroup"><tr role="row">
          {['活动 / 任务', '节点', '状态', '用量 / 授予', '运行详情', '进程'].map((column) =>
            <th key={column} role="columnheader" scope="col">{column}</th>
          )}
        </tr></thead>
        <tbody role="rowgroup">{runs.map((run) => {
          const selected = run.id === initialId;
          const task = (snapshot.tasks ?? []).find((item) => item.id === run.task_id);
          const node = nodes.find((item) => item.id === run.node_id);
          return <tr key={run.id} role="row" ref={selected ? selectedRow : undefined}
            className={selected ? 'selected-record' : undefined} aria-current={selected || undefined}>
            <td role="cell">
              <strong>{task?.title ?? '未命名任务'}</strong>
              <small>{roleLabel(run.kind)} · {run.tool}</small>
              {executionFailureHint(run) && <small className="hold">{executionFailureHint(run)}</small>}
              {run.detail && <details className="run-detail">
                <summary>详情</summary>
                <p>{run.detail}</p>
                <code>B {run.base || '未记录'}<br />H {run.head || '未记录'}</code>
              </details>}
            </td>
            <td role="cell">{run.node_id === 'center' ? '中心程序执行' : node?.name ?? '主机未命名'}</td>
            <td role="cell"><Status value={runDetailState(run)} />{runDeliveryLabel(run) && <details><summary>{runDeliveryLabel(run)}</summary><RunDeliveryOutcome run={run}/></details>}</td>
            <td role="cell">
              {duration(run.elapsed_seconds)}
              <small>{run.progress_version === 1 && run.kind === 'implement' && run.grant_seconds === 0
                ? '进度监管 · 无固定限时' : `/ ${duration(run.grant_seconds)}`}</small>
              {run.progress && <small>{run.progress.state === 'needs_confirmation' ? '进展待确认' : '已观察到活动'}
                {' · '}{time(run.progress.checked_at)}</small>}
            </td>
            <td role="cell"><details>
              <summary ref={selected ? selectedDetails : undefined}>技术详情</summary>
              <code>{run.id}</code>
              <p>节点：{run.node_id}</p>
              <p>租约截止 {time(run.lease_until)}</p>
              <p>代次 {run.generation} · 授权 {run.authorization_version}</p>
            </details></td>
            <td role="cell"><div className="run-stop-state">
              <span className={`status ${run.quiescent ? 'green' : 'neutral'}`}>{run.quiescent ? '已确认静止' : '未确认静止'}</span>
              {run.state === 'lost' && !run.quiescent && <button type="button" className="secondary" onClick={() => setStopDraft({ ...run })}>
                填写停止证据
              </button>}
            </div></td>
          </tr>;
        })}</tbody>
      </table></div> : <Empty title="尚无实际运行">真实受管活动会显示工具、用时和进度检查。</Empty>}
    </section>
  </>;
}
