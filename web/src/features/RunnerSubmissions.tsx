import type { FormEvent, ReactNode } from 'react';
import type { NodeSnapshot, Requirement } from '../api.generated';
import type { LocalClient } from '../api/localClient';
import { runnerAllows } from '../api/workspaceAccess';
import { Empty, Feedback, Field, time } from '../components/ui';
import { useAction } from '../hooks/useAction';
import { RunnerRequirementID } from './RunnerRequirementReceipt';

type Props = {
  visible: boolean;
  snapshot: NodeSnapshot;
  stale: boolean;
  related: string;
  setRelated: (id: string) => void;
  client: LocalClient;
  refresh: () => void;
  onReceipt: (record?: Requirement) => void;
  receipt: ReactNode;
};

export function RunnerSubmissions({ visible, snapshot, stale, related, setRelated, client, refresh, onReceipt, receipt }: Props) {
  const action = useAction(refresh);
  const { node } = snapshot;
  const canSubmit = runnerAllows(snapshot, 'submit_requirement');
  const requirements = runnerAllows(snapshot, 'read_own_requirements') ? snapshot.requirements ?? [] : [];
  const tasks = snapshot.workbench ? (snapshot.tasks ?? []).filter(task =>
    Boolean(snapshot.runs?.some(run => run.node_id === node.id && run.task_id === task.id)) &&
    (snapshot.assigned_task_ids?.includes(task.id) ? runnerAllows(snapshot, 'read_assigned_tasks') : runnerAllows(snapshot, 'read_own_runs'))) : [];
  const missing = Boolean(related && !tasks.some(task => task.id === related));
  const blocked = action.busy || stale || !canSubmit || missing;

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (blocked) return;
    const form = event.currentTarget;
    const data = new FormData(form);
    const proposal = { title: String(data.get('title')).trim(), body: String(data.get('body')).trim(),
      ...(related ? { related_task_id: related } : {}) };
    if (await action.execute(async () => {
      onReceipt();
      const result = await client.submitRequirement(proposal, node.id);
      if (!result || result.source_node_id !== node.id || !result.id) {
        throw new Error('无法核对本机提交回执，请先查看本机提交记录。');
      }
      onReceipt(result);
    }, '需求已提交到中心需求池。')) {
      form.reset();
      setRelated('');
    }
  }

  // Retain only this node's unsent form while switching Dock pages.
  return <div hidden={!visible}>
    <div className="overview-layout">
      <div>
        <Feedback error={action.error} notice={stale ? undefined : action.notice} />
        <form className="panel form-stack runner-requirement-form" onSubmit={submit}>
          <Field label="需求标题"><input disabled={action.busy || !canSubmit} name="title" required maxLength={200} /></Field>
          <Field label="原始需求与成功条件"><textarea disabled={action.busy || !canSubmit} name="body" required rows={6} /></Field>
          {(tasks.length > 0 || missing) && <Field label="关联本机任务">
            <select name="related_task_id" value={related} onChange={event => setRelated(event.target.value)} disabled={action.busy || stale || !canSubmit}>
              <option value="">不关联任务</option>
              {missing && <option disabled value={related}>原关联任务已不可用</option>}
              {tasks.map(task => <option key={task.id} value={task.id}>{task.title} · {task.id.slice(-8)}</option>)}
            </select>
          </Field>}
          {missing && <p role="alert">原关联任务已不可用，请重新选择或明确取消关联后再提交。</p>}
          {!snapshot.workbench && snapshot.project_name && <p className="muted">当前中心支持普通需求，未提供任务关联。请联系 Owner 核对版本。</p>}
          <div className="form-footer">
            <small>{stale ? '当前仅可编辑草稿，重连后请核对关联任务再提交。' : '由 Leader 与 Owner 在中心核对。提交不会批准或派发任务。'}</small>
            <button className="primary" disabled={blocked}>提交到中心</button>
          </div>
          {!snapshot.project_name && <p className="muted">中心尚未创建项目，请联系 Owner 完成项目设置。</p>}
          {snapshot.project_name && !canSubmit && <p className="muted">本机没有提交需求权限，请联系 Owner 核对。</p>}
        </form>
      </div>
      {visible && <div className="overview-priority">
        {receipt}
        <section className="runner-submissions">
          <div className="subheading"><h2>本机提交记录 <span className="count">{requirements.length}</span></h2></div>
          {requirements.length ? <div className="requirement-grid">{requirements.map((requirement) =>
            <article className="panel" key={requirement.id}>
              <div className="record-meta">
                <span>{requirement.state === 'withdrawn' ? (stale ? '上次确认已撤回' : '已撤回') : '已记录'} · v{requirement.version}</span>
              </div>
              <h2>{requirement.title}</h2><p className="preserve-lines">{requirement.body}</p>
              {requirement.related_task_id && <p>关联任务：{tasks.find(task => task.id === requirement.related_task_id)?.title ?? '当前不可见'}</p>}
              <small className="muted">提交于 {time(requirement.created_at)}</small>
              <RunnerRequirementID id={requirement.id} inHistory />
            </article>)}</div> : <div className="panel"><Empty title="尚未提交需求">本机提交的需求及中心回执会保存在这里。</Empty></div>}
        </section>
      </div>}
    </div>
  </div>;
}
