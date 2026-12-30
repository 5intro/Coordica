import type { FormEvent, ReactNode } from 'react';
import type { NodeSnapshot, Requirement } from '../api.generated';
import type { LocalClient } from '../api/localClient';
import { Empty, Feedback, Field, time } from '../components/ui';
import { useAction } from '../hooks/useAction';
import { RunnerRequirementID } from './RunnerRequirementReceipt';

type Props = {
  visible: boolean;
  snapshot: NodeSnapshot;
  stale: boolean;
  client: LocalClient;
  refresh: () => void;
  onReceipt: (record?: Requirement) => void;
  receipt: ReactNode;
};

export function RunnerSubmissions({ visible, snapshot, stale, client, refresh, onReceipt, receipt }: Props) {
  const action = useAction(refresh);
  const { node } = snapshot;
  const requirements = snapshot.requirements ?? [];

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (stale || !snapshot.project_name) return;
    const form = event.currentTarget;
    const data = new FormData(form);
    const proposal = { title: String(data.get('title')).trim(), body: String(data.get('body')).trim() };
    if (await action.execute(async () => {
      onReceipt();
      const result = await client.submitRequirement(proposal, node.id);
      if (!result || result.source_node_id !== node.id || !result.id) {
        throw new Error('无法核对本机提交回执，请先查看本机提交记录。');
      }
      onReceipt(result);
    }, '需求已提交到中心需求池。')) form.reset();
  }

  // Retain only this node's unsent form while switching Dock pages.
  return <div hidden={!visible}>
    <div className="overview-layout">
      <div>
        <Feedback {...action} />
        <form className="panel form-stack runner-requirement-form" onSubmit={submit}>
          <Field label="需求标题"><input disabled={action.busy} name="title" required maxLength={200} /></Field>
          <Field label="原始需求与成功条件"><textarea disabled={action.busy} name="body" required rows={6} /></Field>
          <div className="form-footer">
            <small>由 Owner 在中心需求池核对需求，决定是否创建和批准任务。</small>
            <button className="primary" disabled={action.busy || stale || !snapshot.project_name}>提交到中心</button>
          </div>
          {!snapshot.project_name && <p className="muted">中心尚未创建项目，请联系 Owner 完成项目设置。</p>}
        </form>
      </div>
      {visible && <div className="overview-priority">{receipt}</div>}
      {visible && <section className="runner-submissions">
        <div className="subheading"><h2>本机提交记录 <span className="count">{requirements.length}</span></h2></div>
        {requirements.length ? <div className="requirement-grid">{requirements.map((requirement) =>
          <article className="panel" key={requirement.id}>
            <div className="record-meta">
              <span>{requirement.state === 'withdrawn' ? (stale ? '上次确认已撤回' : '已撤回') : '已记录'} · v{requirement.version}</span>
            </div>
            <h2>{requirement.title}</h2><p className="preserve-lines">{requirement.body}</p>
            <small className="muted">提交于 {time(requirement.created_at)}</small>
            <RunnerRequirementID id={requirement.id} inHistory />
          </article>)}</div> : <div className="panel"><Empty title="尚未提交需求">本机提交的需求及中心回执会保存在这里。</Empty></div>}
      </section>}
    </div>
  </div>;
}
