import { useEffect, useRef, useState, type FormEvent } from 'react';
import { messageOf, type ApiClient } from '../api/client';
import { importProblem, importRequirement, readOriginal } from '../api/requirementOriginal';
import { useAction } from '../hooks/useAction';
import { Feedback, Field } from '../components/ui';

type Selection = { status: 'reading' } | { status: 'error'; error: string }
  | { status: 'ready'; file: Awaited<ReturnType<typeof readOriginal>> };

export function RequirementComposer({ client, projectID, refresh, onSaved }: {
  client: ApiClient; projectID?: string; refresh: () => void; onSaved: (importedID?: string) => void;
}) {
  const [selection, setSelection] = useState<Selection>();
  const input = useRef<HTMLInputElement>(null);
  const generation = useRef(0);
  useEffect(() => () => { generation.current++; }, []);
  // File defaults follow the selection until the Owner types in each field.
  const [editedTitle, setTitle] = useState<string>();
  const [editedBody, setBody] = useState<string>();
  const file = selection?.status === 'ready' ? selection.file : undefined;
  const title = editedTitle ?? file?.filename.replace(/\.[^.]+$/, '') ?? '';
  const body = editedBody ?? file?.preview ?? '';
  const problem = file ? importProblem(title, body) : '';
  const action = useAction(refresh);
  const disabled = action.busy || !title.trim() || !body.trim() || !!problem || (!!selection && (!file || !projectID));

  async function choose(next?: File) {
    const current = ++generation.current;
    if (!next) {
      if (input.current) input.current.value = '';
      setSelection(undefined);
      return;
    }
    setSelection({ status: 'reading' });
    try {
      const result = await readOriginal(next);
      if (generation.current === current) setSelection({ status: 'ready', file: result });
    } catch (error) {
      if (generation.current === current) setSelection({ status: 'error', error: messageOf(error) });
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (disabled) return;
    const current = generation.current;
    let importedID: string | undefined;
    const saved = await action.execute(async () => {
      if (file && projectID) {
        const result = await importRequirement(client, {
          project_id: projectID, title: title.trim(), body, filename: file.filename, content_base64: file.content_base64,
        });
        importedID = result.id;
      } else {
        await client.write('/requirements', { title: title.trim(), body: body.trim() });
      }
    }, '需求已记录。');
    if (saved && generation.current === current) onSaved(importedID);
  }

  return <form className="form-stack requirement-composer" onSubmit={submit}>
    <Feedback {...action} />
    {projectID && <div>
      <Field label="导入规划书（可选）" hint="支持 UTF-8 的 .txt、.md，最多 64 KiB。保存需求时才上传原件。">
        <input type="file" ref={input} accept=".txt,.md" disabled={action.busy} onChange={e => void choose(e.target.files?.[0])} />
      </Field>
      {selection && <div className="actions">
        {selection.status === 'reading' && <span role="status">正在读取文件…</span>}
        {selection.status === 'error' && <Feedback error={selection.error} />}
        {file && <span className="break-word">{file.filename} · {file.size} 字节</span>}
        <button type="button" className="text-button" disabled={action.busy} onClick={() => void choose()}>移除文件</button>
      </div>}
      {file && <Field label="规划书原件预览" hint="可在下方编辑需求。保存后，原件与需求正文分别保留。">
        <textarea readOnly rows={4} value={file.preview} />
      </Field>}
    </div>}
    <Field label="需求标题"><input value={title} disabled={action.busy} onChange={e => setTitle(e.target.value)} required /></Field>
    <Field label="原始需求与成功条件">
      <textarea rows={6} value={body} disabled={action.busy} onChange={e => setBody(e.target.value)} required placeholder="想解决什么问题？什么结果代表完成？" />
    </Field>
    <Feedback error={problem} />
    <button className="primary align-end" disabled={disabled}>保存需求</button>
  </form>;
}
