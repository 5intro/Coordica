import { useEffect, useState } from 'react';
import { ApiClient, messageOf } from '../api/client';

type UpdateStatus = {
  build: { commit: string; clean: boolean; platform: string };
  state: 'idle' | 'unconfigured' | 'checking' | 'unavailable' | 'current' | 'available' | 'staging' | 'staged' | 'activating';
  can_activate?: boolean;
  message: string;
  offer?: { id: string; tag: string; commit: string };
};
function validState(value: UpdateStatus): boolean {
  return Boolean(value?.build && typeof value.build.commit === 'string' && typeof value.message === 'string' &&
    ['idle', 'unconfigured', 'checking', 'unavailable', 'current', 'available', 'staging', 'staged', 'activating'].includes(value.state) &&
    (!['available', 'staging', 'staged', 'activating'].includes(value.state) || Boolean(value.offer && /^[0-9a-f]{64}$/.test(value.offer.id) && typeof value.offer.tag === 'string' && typeof value.offer.commit === 'string')));
}

// The local API owns trust, offer identity and download state. No browser
// supplies a release URL, executable path or signing key. A staged download
// is not an installed update.
export function UpdateControl({ client }: { client: ApiClient }) {
  const [status, setStatus] = useState<UpdateStatus>();
  const [error, setError] = useState('');
  const [pending, setPending] = useState(false);
  const [requestedCommit, setRequestedCommit] = useState('');
  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const controller = new AbortController();
    const read = async () => {
      let delay = status?.state === 'activating' ? 1_500 : 60_000;
      try {
        const next = await client.read<UpdateStatus>('/local/update', controller.signal);
        if (!validState(next)) throw new Error('更新状态无法核实。');
        if (stopped) return;
        setStatus(next); setError('');
        if (next.state === 'checking' || next.state === 'staging' || next.state === 'activating') delay = 1_500;
      } catch (failure) {
        if (stopped) return;
        setError(messageOf(failure));
      } finally { if (!stopped) timer = setTimeout(read, delay); }
    };
    void read();
    return () => { stopped = true; clearTimeout(timer); controller.abort(); };
  }, [client, status?.state]);
  async function action(kind: 'check' | 'stage' | 'install') {
    if (pending || (kind !== 'check' && (!status?.offer || error || (kind === 'stage' ? status.state !== 'available' : status.state !== 'staged' || !status.can_activate)))) return;
    if (kind !== 'check' && status?.can_activate && status.offer) setRequestedCommit(status.offer.commit);
    setPending(true); setError('');
    try {
      const next = await client.write<UpdateStatus>(`/local/update/${kind}`, kind !== 'check' ? { offer_id: status!.offer!.id } : {}, undefined,
        { 'X-Coordica-Local': '1' }, validState);
      setStatus(next);
    } catch (failure) {
      setError(messageOf(failure));
      // Do not repeat an uncertain download request. Read the original local status.
      try { const next = await client.read<UpdateStatus>('/local/update'); if (validState(next)) { setStatus(next); setError(''); } } catch { /* retain uncertainty */ }
    } finally { setPending(false); }
  }
  const busy = pending || status?.state === 'checking' || status?.state === 'staging' || status?.state === 'activating';
  const canCheck = !busy && status?.state !== 'unconfigured' && (status?.state !== 'staged' || status.can_activate);
  return <details className="workspace-update">
    <summary className={status?.state === 'available' && !error ? 'status warning' : 'text-button'} aria-label="本机软件更新">
      {status?.state === 'available' && !error ? '发现更新' : '软件更新'}
    </summary>
    <div className="workspace-update-panel" role="status">
      <strong>{status?.offer?.tag ?? '本机程序'}</strong>
      {status?.build.commit && <small>当前提交 {status.build.commit.slice(0, 8)}{!status.build.clean && '（构建身份未确认）'}</small>}
      {status?.offer && <small>目标提交 {status.offer.commit.slice(0, 8)}</small>}
      <p>{error || (requestedCommit && status?.build.clean && status.build.commit === requestedCommit ? '已启动目标版本。' : status?.message) || '正在读取本机更新状态…'}</p>
      <div className="actions">
        <button type="button" className="secondary" disabled={!canCheck} onClick={() => void action('check')}>检查更新</button>
        {status?.state === 'available' && !error && <button type="button" className="primary" disabled={busy} onClick={() => void action('stage')}>{status.can_activate ? '更新并重启' : '下载并校验'}</button>}
        {status?.can_activate && status.state === 'staged' && !error && <button type="button" className="primary" disabled={busy} onClick={() => void action('install')}>重试安装并重启</button>}
        {status?.state === 'staged' && <small>安装与重启尚未执行。</small>}
      </div>
    </div>
  </details>;
}
