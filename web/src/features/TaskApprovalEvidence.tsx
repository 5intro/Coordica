import type { Capability, Node, ScopePathIssue, Task, ToolScheduling } from '../api.generated';
import type { RoutingFields } from './TaskRouting';
import { nodeIdentity, dispatchWaitLabel } from './WorkShares';
import { time } from '../components/ui';

export function TaskAllowedPaths({ paths }: { paths: Task['allowed_paths'] }) {
  return <div className="code-list">
    {paths?.map((path) => <code key={path}>{path}</code>)}
  </div>;
}

function ContractText({ title, text }: { title: string; text: string }) {
  const long = text.length > 480 || text.split(/\r\n?|\n/).length > 5;
  return <div>
    <h4>{title}</h4>
    {long ? <details>
      <summary>查看完整{title}</summary>
      <p className="preserve-lines">{text}</p>
    </details> : <p className="preserve-lines">{text}</p>}
  </div>;
}

function codexProbeSummary(runner?: Node) {
  if (!runner) return '当前快照中没有该 Runner 的报告。';
  if (runner.revoked) return '该 Runner 的配对已撤销。';
  const report = runner.capabilities?.find((capability) => capability.tool === 'codex');
  if (!report) return '该 Runner 上次未报告 Codex 探测结果。';
  if (report.available) return '上次上报的 Codex 版本探测通过。此项探测未验证任务工作区内的命令执行。';
  if (report.installed) return '上次已检测到 Codex 可执行文件，版本探测尚未通过。';
  return '上次上报未确认 Codex 可执行文件可用。';
}

function reportedCapability(report?: Capability) {
  if (!report) return '未上报此工具';
  if (!report.available) return report.installed ? '版本探测未通过' : '未检测到可用工具';
  return report.structured && report.cancel ? '版本探测通过' : '版本探测通过，尚缺受管执行能力';
}

function configuredRole(node: Node, preference?: ToolScheduling) {
  if (!node.scheduling_configured) return '沿用节点默认调度设置';
  if (!preference) return '未配置开发任务';
  return preference.enabled && preference.implement ? '已配置开发任务' : '未启用开发任务';
}

function RunnerToolReports({ tool, nodes, stale }: { tool: string; nodes: Node[]; stale: boolean }) {
  const paired = nodes.filter((node) => !node.revoked);
  return <>
    <p>未指定 Runner，按现有规则分配</p>
    <p>任务只使用 {tool}。以下为上次上报，能否领取由中心检查。</p>
    {stale ? <p>暂时无法核对 Runner 报告。</p> : !paired.length ? <p>尚无配对 Runner 报告。</p>
      : <ul className="task-runner-reports" aria-label={`${tool} Runner 报告`}>
        {paired.map((node) => {
          const capability = node.capabilities?.find((item) => item.tool === tool);
          const preference = node.tools?.find((item) => item.tool === tool);
          const hasSettings = preference || capability?.installed || capability?.available;
          const route = new URLSearchParams({ nodeFilter: node.id, id: hasSettings ? `${node.id}/${tool}` : 'none' });
          if (hasSettings) route.set('tool', tool);
          return <li key={node.id}>
            <strong>{node.name}</strong>
            <p>{reportedCapability(capability)} · {configuredRole(node, preference)}</p>
            <a href={`#agents?${route}`}
              aria-label={hasSettings ? `${node.name} 的 ${tool} 设置` : `${node.name} 的 Agent 报告`}>
              {hasSettings ? '工具设置' : '主机报告'}
            </a>
          </li>;
        })}
      </ul>}
  </>;
}

export function TaskApprovalEvidence({ task, runner, nodes, snapshotStale, scopeIssue }: {
  task: Task & RoutingFields; runner?: Node; nodes: Node[]; snapshotStale: boolean; scopeIssue?: ScopePathIssue;
}) {
  const directedNodeID = task.development_node_id || task.assigned_node_id;
  const directed = nodes.find(n => n.id === directedNodeID);
  return <section className="task-approval-evidence" aria-label="批准前核对">
    <h3>批准前核对</h3>
    <div className="task-approval-facts">
      <ContractText title="目标与非目标" text={task.description} />
      <ContractText title="验收" text={task.acceptance} />
      <div>
        <h4>允许修改的路径</h4>
        {task.allowed_paths?.length ? <TaskAllowedPaths paths={task.allowed_paths} /> : <p>无已列出的允许路径</p>}
        {scopeIssue && <p role="status">{scopeIssue.message} 请使用「调整范围」修正草稿，修正后另行批准。</p>}
      </div>
      <div>
        <h4>执行主机{!task.codex_pilot_node_id && !task.verification && ` · ${task.tool}`}</h4>
        {task.codex_pilot_node_id
          ? <>
            <p>指定 Runner · {runner?.name ?? task.codex_pilot_node_id}</p>
            <p>{codexProbeSummary(runner)}</p>
            {runner && !runner.revoked && <p>
              {snapshotStale ? '中心状态未刷新。' : ''}最近上报：{time(runner.last_seen)}。当前是否在线和能否领取仍待确认。
            </p>}
            {runner && <a href={`#agents?nodeFilter=${encodeURIComponent(runner.id)}`}>查看该主机的 Agent 报告</a>}
          </>
          : directedNodeID ? <>
              <p>指定开发 Runner · {nodeIdentity(directedNodeID, nodes)}</p>
              <p>{directed ? reportedCapability(directed.capabilities?.find(cap => cap.tool === task.tool)) : '未找到节点报告'}。中心领取时重新核验。</p>
              {task.dispatch_wait_reason && <p className="hold">{dispatchWaitLabel(task.dispatch_wait_reason)}</p>}
              {directed && <a href={`#agents?nodeFilter=${encodeURIComponent(directed.id)}`}>查看该主机的 Agent 报告</a>}
            </> : task.verification ? <p>未指定 Runner，按现有规则分配</p>
            : <RunnerToolReports tool={task.tool} nodes={nodes} stale={snapshotStale} />}
      </div>
    </div>
  </section>;
}
