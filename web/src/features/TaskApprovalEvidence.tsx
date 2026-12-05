import type { Task } from '../api.generated';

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

export function TaskApprovalEvidence({ task, runnerName }: { task: Task; runnerName?: string }) {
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
          ? <p>指定 Runner · {runnerName ?? task.codex_pilot_node_id}</p>
          : <p>未指定 Runner，按现有规则分配</p>}
      </div>
    </div>
  </section>;
}
