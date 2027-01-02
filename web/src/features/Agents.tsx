import { useEffect, useMemo, useState } from 'react';
import { activityState } from './taskState';
import { useRouteField } from '../hooks/useRouteField';
import type { Snapshot } from '../api.generated';
import type { Page } from '../App';
import { ApiClient } from '../api/client';
import { Empty, SectionTitle, Status, runStatus, roleLabel, platformLabel, duration, time } from '../components/ui';
import { NodeManagement, RevokeNode } from './NodeManagement';
import { NodeConfigure } from './NodeConfigure';
import { NodeOwnTestPermission } from './NodeOwnTestPermission';
import { FormalExecutionDiagnostic } from './FormalExecutionDiagnostic';
import { NodeBuildIdentity } from "./NodeBuildIdentity";
import { RunnerPreflightStatus } from './RunnerPreflightStatus';
import { DSHDiscovery } from './DSHDiscovery';
import { AgentSettings } from './AgentSettings';
import { agentRows, currentWork, matches, nodePresence } from './management';
import type { NodePresence } from './management';
import { PoolInspection } from '../components/material/PoolInspection';
import { DispatchHostStatus } from './DispatchDiagnostics';

const presenceLabels: Record<NodePresence, string> = { online: '在线', offline: '断联', unknown: '状态待核对', revoked: '已删除' };
export function Agents({ snapshot, client, refresh, navigate, snapshotReceivedAt, snapshotStale = false }: { snapshotReceivedAt?: number; snapshotStale?: boolean; snapshot: Snapshot; client: ApiClient; refresh: () => void; navigate: (page: Page, id?: string) => void }) {
  const [query, setQuery] = useRouteField('agents', 'query', '');
  const [nodeFilter, setNodeFilter] = useRouteField('agents', 'nodeFilter', 'all');
  const [tool, setTool] = useRouteField('agents', 'tool', 'all');
  const [availability, setAvailability] = useRouteField('agents', 'availability', 'all');
  const [selected, setSelected] = useRouteField('agents', 'id');
  const [hostStatus, setHostStatus] = useRouteField('agents', 'hostStatus', 'active');
  const anchor = useMemo(() => snapshotReceivedAt ?? performance.now(), [snapshot, snapshotReceivedAt]);
  const [clock, setClock] = useState(() => performance.now());
  const elapsed = Math.max(0, clock - anchor);
  const serverTime = Date.parse(snapshot.server_time ?? '');
  const now = serverTime + elapsed;
  // If the last successful dashboard snapshot has itself aged out, the
  // Center connection is unverified, not proof that a particular node is down.
  const centerStale = snapshotStale || elapsed > 15000;
  useEffect(() => {
    const timer = window.setInterval(() => setClock(performance.now()), 3000);
    return () => window.clearInterval(timer);
  }, []);
  const [removed, setRemoved] = useState<Set<string>>(() => new Set());
  const allNodes = snapshot.nodes ?? [];
  // Only a successful server revocation may hide a node immediately. An
  // older poll cannot resurrect it; the persisted revoked record is history.
  const nodes = allNodes.filter((node) => !removed.has(node.id) || node.revoked);
  const historyCount = allNodes.filter((node) => node.revoked || removed.has(node.id)).length;
  const archived = hostStatus === 'revoked' || availability === 'revoked';
  const presence = (node: typeof nodes[number]) => nodePresence(node, centerStale, now);
  const listed = nodes.filter((node) => archived ? node.revoked : !node.revoked && (hostStatus === 'active' || presence(node) === hostStatus));
  const rows = agentRows({ ...snapshot, nodes: listed });
  const tools = [...new Set(rows.map((row) => row.toolId).filter(Boolean))];
  const shown = rows.filter(({ node, capability, toolId }) => (nodeFilter === 'all' || node.id === nodeFilter) && (tool === 'all' || toolId === tool) && (availability === 'all' || availability === 'revoked' || (availability === 'available' ? capability?.available : availability === 'unknown' ? !capability : capability?.available === false)) && matches(query, [node.id, node.name, node.platform, toolId, capability?.protocol, capability?.version, toolId === 'dsh' ? undefined : capability?.detail]));
  const live = (snapshot.runs ?? []).filter(currentWork);
  // Preserve unresolved work even if a host is deleted or the tool is no
  // longer detected. These are Run records, not evidence of an installed CLI.
  const orphaned = live.filter((run) => {
    const node = allNodes.find((n) => n.id === run.node_id);
    if (!node || ((node.revoked || removed.has(node.id)) && !archived)) return true;
    const hostRows = agentRows({ ...snapshot, nodes: [node] });
    return !hostRows.some((row) => !row.toolId || row.toolId === run.tool);
  });
  const selection = shown.find((row) => `${row.node.id}/${row.toolId}` === selected || row.node.id === selected) ?? (selected ? undefined : shown[0]);
  function nodeRemoved(id: string) {
    setRemoved((previous) => new Set([...previous, id]));
    setSelected('');
    if (nodeFilter === id) setNodeFilter('all');
  }
  function toggleHistory() {
    setHostStatus(archived ? 'active' : 'revoked');
    setAvailability('all'); setTool('all'); setNodeFilter('all'); setSelected(''); setQuery('');
  }
  const state = (node: typeof nodes[number], cap: typeof rows[number]['capability']) => node.revoked ? '已撤销' : cap ? (presence(node) === 'online' ? '' : '上次报告 · ') + (cap.available ? '版本探测通过' : '探测异常') : '可用性未知';
  const work = (nodeId: string, toolId: string) => live.filter((run) => run.node_id === nodeId && (!toolId || run.tool === toolId));
  return <><SectionTitle title="Agent 管理" actions={<NodeManagement client={client} refresh={refresh}/>}/>
    <div className="task-toolbar"><input type="search" aria-label="搜索 Agent" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="主机或 Agent"/><details className="filter-options"><summary>筛选</summary><div className="actions"><select aria-label="Agent 节点" value={nodeFilter} onChange={(e) => setNodeFilter(e.target.value)}><option value="all">全部主机</option>{listed.map((node) => <option key={node.id} value={node.id}>{node.name}</option>)}</select><select aria-label="Agent 工具" value={tool} onChange={(e) => setTool(e.target.value)}><option value="all">全部工具</option>{tools.map((value) => <option key={value}>{value}</option>)}</select><select aria-label="Agent 可用性" value={availability} onChange={(e) => { setAvailability(e.target.value); if (e.target.value === 'revoked') { setTool('all'); setNodeFilter('all'); setSelected(''); } }}><option value="all">全部可用性</option><option value="available">探测可用 · 未撤销</option><option value="unavailable">不可用</option><option value="unknown">未知 / 未报告</option><option value="revoked">已删除（历史）</option></select><select aria-label="主机连接状态" value={hostStatus} onChange={(e) => { setHostStatus(e.target.value); setAvailability('all'); setNodeFilter('all'); setTool('all'); setSelected(''); }}><option value="active">全部未删除主机</option><option value="online">在线</option><option value="offline">断联</option><option value="unknown">状态待核对</option><option value="revoked">已删除（历史）</option></select></div></details><button className="text-button" onClick={toggleHistory}>{archived ? '返回主机列表' : `已删除节点（${historyCount}）`}</button><span className="count">{new Set(shown.map((row) => row.node.id)).size} 台主机 · {live.length} 项活动记录</span></div>
    <div className={`agent-layout ${selection ? 'has-selection' : ''}`}><section className="panel agent-directory" aria-label="主机与 Agent">{shown.length ? <div className="table-scroll"><table className="agent-directory-table"><thead><tr><th>主机</th><th>已探测 Harness</th><th>接到的任务</th></tr></thead><tbody>{nodes.flatMap((node) => shown.filter((row) => row.node.id === node.id).map(({ capability, toolId }, index, hostRows) => <tr key={`${node.id}/${toolId}`}>
      {index === 0 && <td rowSpan={hostRows.length} className="agent-host-cell"><strong>{node.name}</strong><span className={`host-presence ${presence(node)}`}><i aria-hidden="true"/>{presenceLabels[presence(node)]}</span>{node.local_center && <small>Center 内置主机 · 无需配对</small>}<small>{platformLabel(node.platform)}</small><small>节点活动 {live.filter((r) => r.node_id === node.id).length} / 容量 {node.capacity}</small>{!centerStale && snapshot.dispatch_diagnostics?.nodes?.find(d=>d.node_id===node.id) && <small>当前领取预检 {snapshot.dispatch_diagnostics.nodes.find(d=>d.node_id===node.id)!.implementable + snapshot.dispatch_diagnostics.nodes.find(d=>d.node_id===node.id)!.reviewable} 项</small>}<small>最后上报 {time(node.last_seen)}</small></td>}
      <td><button className="agent-pick" aria-pressed={selection?.node.id === node.id && selection?.toolId === toolId} onClick={() => setSelected(`${node.id}/${toolId}`)}><strong>{toolId || (node.capabilities?.length ? '未发现已安装工具' : '未报告工具')}</strong><span>{state(node, capability)}</span></button></td>
      <td className="agent-work-cell">{work(node.id, toolId).length ? work(node.id, toolId).map((run) => {
        const status = activityState(run);
        return <button key={run.id} className="agent-work" onClick={() => navigate('runs', run.id)}>
          <strong>{snapshot.tasks?.find((t) => t.id === run.task_id)?.title ?? '未命名任务'}</strong>
          <small>{roleLabel(run.kind)} · <Status value={status} label={runStatus(status)}/> · {duration(run.elapsed_seconds)}</small>
          {(run.model || run.reasoning_effort) && <small>{run.model} {run.reasoning_effort}</small>}
        </button>;
      }) : <span className="muted">暂无活动任务</span>}</td>
    </tr>))}</tbody></table></div> : <Empty title={archived ? '没有已删除的匹配节点' : allNodes.some((node) => !node.revoked && !removed.has(node.id)) ? '没有匹配 Agent' : '尚无 Agent 节点'}>配对主机后显示实际已探测工具；已删除节点保留在历史中。</Empty>}</section>
    {selection && <PoolInspection title={`${selection.toolId || selection.node.name} 配置`}><section className="panel agent-editor"><div className="subheading"><h2>{selection.toolId || '主机配置'}</h2><button className="text-button" onClick={() => setSelected('none')}>取消选择</button></div><p className="muted">{selection.node.name}{selection.node.local_center && " · Center 内置开发主机"}</p>{selection.node.local_center && <p className="muted">使用本机已安装的 Agent。首次需在主机设置中启用新工作并授权工具；调度仍核验任务及隔离预检。</p>}{selection.toolId && <AgentSettings key={`${selection.node.id}/${selection.toolId}`} node={selection.node} defaults={snapshot.automation} capability={selection.capability} tool={selection.toolId} client={client} refresh={refresh}/>}
      {selection.toolId === 'dsh' && <DSHDiscovery node={selection.node} capability={selection.capability} stale={presence(selection.node) !== 'online'}/>}
      <DispatchHostStatus status={snapshot.dispatch_diagnostics?.nodes?.find(d=>d.node_id===selection.node.id)} stale={centerStale} owner/>
      <NodeBuildIdentity node={selection.node} stale={presence(selection.node)!=="online"}/>
      <RunnerPreflightStatus key={`preflight:${selection.node.id}`} node={selection.node} stale={presence(selection.node) !== 'online'}/>
      {selection.node.local_center && <FormalExecutionDiagnostic key={selection.node.id} node={selection.node} client={client} refresh={refresh}/>}
      <NodeOwnTestPermission key={`own-tests:${selection.node.id}`} node={selection.node} client={client} refresh={refresh} stale={snapshotStale} supported={(snapshot as typeof snapshot & {node_tests_supported?:boolean}).node_tests_supported}/>
      <details><summary>主机设置</summary><p className="muted">排空、禁用或撤销不表示进程已经停止。</p><NodeConfigure key={`configure:${selection.node.id}`} node={selection.node} client={client} refresh={refresh}/><RevokeNode key={`revoke:${selection.node.id}`} node={selection.node} client={client} refresh={refresh} onRemoved={nodeRemoved}/></details>
      <details><summary>工具能力与技术详情</summary><p><span>执行认证未提供</span>。版本探测通过不代表执行认证；在线指 30 秒内收到节点上报，不代表进程可执行。</p><code>{selection.node.id}</code><p>{selection.capability?.protocol || '协议未报告'} · {selection.capability?.version || '版本未知'}</p>{selection.capability ? <><p>结构化 {selection.capability.structured ? '是' : '否'} · 取消 {selection.capability.cancel ? '是' : '否'} · 评审 {selection.capability.review ? '是' : '否'}</p><p>只读 {selection.capability.read_only ? '是' : '否'} · 恢复 {selection.capability.resume ? '是' : '否'}</p>{selection.toolId !== 'dsh' && <p>{selection.capability.detail}</p>}</> : <p>尚无能力报告</p>}</details>
    </section></PoolInspection>}{selected && selected !== 'none' && !selection && <PoolInspection title="Agent 不在当前列表"><section className="panel"><Empty title="Agent 不在当前列表">调整筛选，或选择其他 Agent。</Empty></section></PoolInspection>}</div>
    {!!orphaned.length && <section className="panel">
      <h2>{orphaned.every((r) => r.node_id === 'center') ? '中心程序执行' : '其他活动记录'}</h2>
      {orphaned.map((run) => <button className="text-button work-link" key={run.id} onClick={() => navigate('runs', run.id)}>
        {snapshot.tasks?.find((t) => t.id === run.task_id)?.title ?? '未命名任务'} · {run.tool} · {run.node_id === 'center' ? '中心程序' : allNodes.some(n => n.id === run.node_id && (n.revoked || removed.has(n.id))) ? '已删除节点 · 原执行待核对' : allNodes.some(n => n.id === run.node_id) ? '工具未再探测到 · 原执行待核对' : '主机信息缺失'} · {runStatus(activityState(run))}
      </button>)}
    </section>}
  </>;
}
