import type { Node, Task } from '../api.generated';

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

export function TaskApprovalEvidence({ task, runner }: { task: Task; runner?: Node }) {
  return <section className="task-approval-evidence" aria-label="批准前核对">
    <h3>批准前核对</h3>
    <div className="task-approval-facts">
      <ContractText title="目标与非目标" text={task.description} />
      <ContractText title="验收" text={task.acceptance} />
      <div>
        <h4>允许修改的路径</h4>
        {task.allowed_paths?.length ? <TaskAllowedPaths paths={task.allowed_paths} /> : <p>无已列出的允许路径</p>}
      </div>
      <div>
        <h4>执行主机</h4>
        {task.codex_pilot_node_id
          ? <>
            <p>指定 Runner · {runner?.name ?? task.codex_pilot_node_id}</p>
            <p>{codexProbeSummary(runner)}</p>
            {runner && <a href={`#agents?nodeFilter=${encodeURIComponent(runner.id)}`}>查看该主机的 Agent 报告</a>}
          </>
          : <p>未指定 Runner，按现有规则分配</p>}
      </div>
    </div>
  </section>;
}
