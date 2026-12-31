import { useState, type FormEvent } from 'react';
import type { Task } from '../api.generated';
import type { ApiClient } from '../api/client';
import { Field, Feedback } from '../components/ui';
import { useAction } from '../hooks/useAction';
import { scopeLines, scopeInputHint } from './taskScopeInput';
import { ScopePreviewPanel, useScopePreview, type ScopePreviewResponse } from './ScopePreview';

export function TaskScopeEditor({ task, version, initialPaths, supported, stale, client, refresh, close }: {
  task: Task; version: number; initialPaths: string[]; supported?: boolean; stale?: boolean;
  client: ApiClient; refresh: () => void; close: () => void;
}) {
  const [paths, setPaths] = useState(initialPaths.join('\n'));
  const [reason, setReason] = useState('');
  const preview = useScopePreview(client, paths, task.id, version);
  const [acknowledgedPreview, setAcknowledgedPreview] = useState<ScopePreviewResponse>();
  const acknowledged = Boolean(preview.current && acknowledgedPreview === preview.current);
  const action = useAction(refresh);
  const draft = task.state === 'draft';
  const invalid = stale || version !== task.version || (supported && preview.blocked);
  const needsReview = supported && !draft && (!preview.current?.complete || !acknowledged);
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (invalid || needsReview || !reason.trim() || action.busy) return;
    if (await action.execute(() => client.write<Task>(`/tasks/${encodeURIComponent(task.id)}/scope`, {
      expected_version: version, allowed_paths: scopeLines(paths), reason: reason.trim(),
    }), '范围新版本已提交。')) close();
  }
  return <form className="scope-form form-stack" onSubmit={submit}>
    <Field label="完整允许路径" hint={scopeInputHint + (draft ? ' 保存草稿范围不会批准任务。' : ' 提交新范围版本，不修改已发生的授权事实。')}>
      <textarea name="paths" rows={4} required value={paths} onChange={e => {setPaths(e.target.value);setAcknowledgedPreview(undefined);}} />
    </Field>
    {supported && <>
      <ScopePreviewPanel preview={preview} disabled={stale || version !== task.version}/>
      {!draft && <Field label="我已核对新旧范围差异及检查入口，确认授权本次准确路径"><input type="checkbox" checked={acknowledged} disabled={!preview.current?.complete || preview.blocked} onChange={e => setAcknowledgedPreview(e.target.checked ? preview.current : undefined)}/></Field>}
    </>}
    <Field label="变更理由"><textarea name="reason" rows={2} required value={reason} onChange={e => setReason(e.target.value)}/></Field>
    {version !== task.version && <p className="hold">任务版本已变化，请重新打开范围编辑后核对。</p>}
    <Feedback {...action}/>
    <button className="primary align-end" disabled={action.busy || !!invalid || !!needsReview}>{draft ? '保存草稿范围' : '批准新范围'}</button>
  </form>;
}
