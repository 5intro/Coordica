import { useState } from 'react';
import type { Baseline, Initialization, Project } from '../../api.generated';
import type { PreparationControls } from './types';
import { BaselineFields } from './BaselineView';

const textFields = [
  ['requirements', '需求'], ['acceptance', '验收'], ['architecture', '架构'],
  ['modules', '目录与模块责任'], ['conventions', '代码与接口约定'], ['testing', '测试约定'],
  ['functionality', '功能与未完成项'], ['risks', '风险'],
] as const;

export function AgreementRevision({ current, project, client, action, stale }: PreparationControls & {
  current: Initialization; project: Project; stale: boolean;
}) {
  if (current.status !== 'initialized' || !current.approved_baseline) return null;
  return <RevisionEditor key={`${project.id}:${current.version}:${current.digest}`} current={current}
    baseline={current.approved_baseline} project={project} client={client} action={action} stale={stale} />;
}
function RevisionEditor({ current, baseline, project, client, action, stale }: PreparationControls & {
  current: Initialization; baseline: Baseline; project: Project; stale: boolean;
}) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(baseline);
  const [reason, setReason] = useState('');
  const [reviewed, setReviewed] = useState(false);
  const [history, setHistory] = useState<Initialization[] | null>(null);
  const changed = textFields.filter(([key]) => baseline[key] !== draft[key]);
  return <section className="panel">
    <h2>单独修订项目约定</h2>
    <p>当前 v{current.approved_version}。修订不重跑初始化；原分析、旧版本及任务历史仍保留。
      未完成任务需重新授权，执行目录、保护路径和检查政策不在此处修改。</p>
    {current.agreement_revision && <p>本版修订原因：{current.agreement_revision.reason}</p>}
    <button disabled={stale || action.busy} onClick={() => void action.execute(async () => {
      setHistory(await client.read<Initialization[]>('/initialization/agreement-history'));
    }, '已读取历史约定')}>读取约定历史</button>
    {history?.map(record => <details key={record.version}><summary>v{record.version} · {record.agreement_revision?.reason ?? '原始初始化'}</summary>
      <p>摘要：<code>{record.digest}</code></p>
      {record.approved_baseline && <BaselineFields baseline={record.approved_baseline} />}
    </details>)}
    {!editing ? <button disabled={stale || !project.paused || action.busy} onClick={() => setEditing(true)}>编辑协作约定</button>
      : <>
        {textFields.map(([key, label]) => <label key={key}>{label}<textarea value={draft[key]} disabled={action.busy}
          onChange={event => { setDraft({ ...draft, [key]: event.target.value }); setReviewed(false); }} /></label>)}
        <label>修订原因<input value={reason} onChange={event => { setReason(event.target.value); setReviewed(false); }} /></label>
        <h3>待确认差异</h3>
        {changed.length === 0 ? <p>暂无变更</p> : changed.map(([key, label]) => <details key={key} open>
          <summary>{label}</summary><p>修订前：</p><pre className="preserve-lines">{baseline[key]}</pre>
          <p>修订后：</p><pre className="preserve-lines">{draft[key]}</pre>
        </details>)}
        <label><input type="checkbox" checked={reviewed} onChange={event => setReviewed(event.target.checked)} />我已审阅以上差异，确认新版本生效</label>
        <button disabled={stale || action.busy || !project.paused || !reviewed || !changed.length || !reason.trim() ||
          textFields.some(([key]) => !draft[key].trim())}
          onClick={() => void action.execute(() => client.write('/initialization/revise-agreement', {
            expected_version: current.version, digest: current.digest, baseline: draft, reason,
          }), '新版约定已确认，未完成任务需要重新授权')}>确认修订</button>
      </>}
    {!project.paused && <p>请先暂停项目并等待执行停止。</p>}
  </section>;
}
