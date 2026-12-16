import { useEffect, useRef, useState } from 'react';
import type { RequirementDetail, RequirementOriginal, RequirementOriginalDownload } from '../api.generated';
import { messageOf, type ApiClient } from '../api/client';
import { validOriginal, verifiedOriginal } from '../api/requirementOriginal';
import { Feedback } from '../components/ui';

type Props = { client: ApiClient; id: string };

export function OriginalDownload({ client, id, meta }: Props & { meta: RequirementOriginal }) {
  const pending = useRef<AbortController>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  useEffect(() => () => pending.current?.abort(), []);
  if (!validOriginal(meta)) return <Feedback error="无法核对规划书原件记录。" />;
  async function download() {
    if (pending.current) return;
    const controller = new AbortController();
    pending.current = controller;
    setBusy(true);
    setError('');
    try {
      const reply = await client.read<RequirementOriginalDownload>(`/requirements/${encodeURIComponent(id)}/original`, controller.signal);
      const blob = await verifiedOriginal(reply, id, meta);
      if (controller.signal.aborted) return;
      const url = URL.createObjectURL(blob);
      const anchor = document.createElement('a');
      anchor.href = url;
      anchor.download = meta.filename;
      document.body.append(anchor);
      try { anchor.click(); } finally {
        anchor.remove();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
      }
    } catch (failure) {
      if (!controller.signal.aborted) setError(messageOf(failure));
    } finally {
      pending.current = null;
      setBusy(false);
    }
  }

  return <div className="break-word">
    <div className="actions">
      <strong>{meta.filename}</strong>
      <small>{meta.size_bytes} 字节 · 随第 {meta.content_revision} 版导入</small>
      <button type="button" className="secondary" disabled={busy} onClick={() => void download()}>{busy ? '正在核对…' : '下载原件'}</button>
    </div>
    <small>SHA-256 <code>{meta.sha256}</code></small>
    <Feedback error={error} />
  </div>;
}

function OriginalMetadata({ client, id }: Props) {
  const [meta, setMeta] = useState<RequirementOriginal | null>();
  const [error, setError] = useState('');
  useEffect(() => {
    const controller = new AbortController();
    // The exclusive cursor skips the revision list. Original bytes require a separate explicit download.
    void client.read<RequirementDetail>(`/requirements/${encodeURIComponent(id)}?before=1`, controller.signal).then(detail => {
      if (controller.signal.aborted) return;
      if (detail?.requirement?.id !== id) throw new Error('无法核对所选需求的导入来源。');
      setMeta(detail.original ?? null);
    }).catch(failure => { if (!controller.signal.aborted) setError(messageOf(failure)); });
    return () => controller.abort();
  }, [client, id]);
  if (error) return <Feedback error={error} />;
  if (!meta) return <p role="status">{meta === undefined ? '正在核对导入来源…' : '此需求未提供规划书原件记录。'}</p>;
  return <OriginalDownload client={client} id={id} meta={meta} />;
}

export function RequirementOriginalLookup({ client, id }: Props) {
  const [open, setOpen] = useState(false);
  return <details onToggle={e => setOpen(e.currentTarget.open)}>
    <summary>核对规划书原件</summary>
    {open && <OriginalMetadata client={client} id={id} />}
  </details>;
}
