import { useEffect, useRef, useState } from 'react';
import { ApiClient, messageOf } from '../api/client';
import { UpdateTrustDetails, type SupervisorTrust } from './UpdateTrustDetails';
import { UpdateReadinessDetails, readinessState, type UpdateReadiness } from './UpdateReadiness';

export type UpdateBuild = { commit: string; clean: boolean; platform: string; tag?: string };
export type UpdateObservation = { build?: UpdateBuild; restart?: 'pending' | 'target' | 'old' | 'timeout' };
type UpdateStatus = {
  build: UpdateBuild;
  state: 'idle' | 'unconfigured' | 'checking' | 'unavailable' | 'current' | 'available' | 'staging' | 'staged' | 'activating';
  can_activate?: boolean;
  restart_confirmed?: boolean;
  message: string;
  checked_at?: string;
  next_check_at?: string;
  next_manual_check_at?: string;
  failure_code?: string;
  trust?: { source: string; fingerprint?: string };
  supervisor?: SupervisorTrust;
  readiness?: UpdateReadiness;
  staged_offer?: { id: string; tag: string; commit: string };
  offer?: { id: string; tag: string; commit: string };
};
const maintenanceURL = 'https://github.com/5intro/Coordica/blob/main/examples/acceptance/UPDATE-CHANNEL.md#legacy-windows-maintenance';
function localTime(value?: string) {
  const stamp = typeof value === 'string' ? Date.parse(value) : NaN;
  return Number.isFinite(stamp) && stamp > 0 ? new Date(stamp).toLocaleString('zh-CN') : undefined;
}
function hasUnresolvedHandoff(status: UpdateStatus | undefined): boolean {
  return status?.failure_code === 'activation_handoff_unresolved' ||
    (Array.isArray(status?.readiness?.blockers) && status.readiness.blockers.some(issue => issue?.code === 'activation_handoff_unresolved'));
}
function validState(value: UpdateStatus): boolean {
  return Boolean(value?.build && typeof value.build.commit === 'string' && typeof value.message === 'string' &&
    ['idle', 'unconfigured', 'checking', 'unavailable', 'current', 'available', 'staging', 'staged', 'activating'].includes(value.state) &&
    (!['available', 'staging', 'staged', 'activating'].includes(value.state) || Boolean(value.offer && /^[0-9a-f]{64}$/.test(value.offer.id) && typeof value.offer.tag === 'string' && typeof value.offer.commit === 'string')));
}

// The local API owns trust, offer identity and download state. No browser
// supplies a release URL, executable path or signing key. A staged download
// is not an installed update.
export function UpdateControl({ client, onObservation }: { client: ApiClient; onObservation?: (observation: UpdateObservation) => void }) {
  const [status, setStatus] = useState<UpdateStatus>();
  const [error, setError] = useState('');
  const [pending, setPending] = useState(false);
  const manual = useRef({ epoch: 0, inFlight: false });
  const [restart, setRestart] = useState<UpdateObservation['restart']>();
  const restartRef = useRef<{ commit: string; started: number; disconnected: boolean; terminal?: 'target' | 'old' | 'timeout' } | undefined>(undefined);
  const observationRef = useRef(onObservation); observationRef.current = onObservation;
  const [requestedCommit, setRequestedCommit] = useState('');
  function observe(next: UpdateStatus) {
    if (next.state === 'activating' && next.restart_confirmed === true && next.offer && restartRef.current?.commit !== next.offer.commit) {
      restartRef.current = { commit: next.offer.commit, started: Date.now(), disconnected: false };
      setRequestedCommit(next.offer.commit);
    }
    const transition = restartRef.current;
    let result: UpdateObservation['restart'];
    if (transition) {
      if (next.build.clean && next.build.commit === transition.commit && !hasUnresolvedHandoff(next)) transition.terminal = 'target';
      // An observed restart confirmation is a durable handoff, not a
      // promise that a later old/staged response proves it was rolled back.
      else if (!transition.terminal && next.state !== 'activating' && !hasUnresolvedHandoff(next)) transition.terminal = 'old';
      else if (!transition.terminal && Date.now() - transition.started > 180_000) transition.terminal = 'timeout';
      result = restartRef.current ? transition.terminal ?? 'pending' : undefined;
    }
    setRestart(result); observationRef.current?.({ build: next.build, restart: result });
  }
  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const controller = new AbortController();
    const read = async () => {
      let delay = restartRef.current && !restartRef.current.terminal || status?.state === 'activating' ? 1_500 : 60_000;
      const epoch = manual.current.epoch;
      try {
        const next = await client.read<UpdateStatus>('/local/update', controller.signal);
        if (!validState(next)) throw new Error('更新状态无法核实。');
        if (stopped) return;
        // A delayed poll cannot overwrite a more recent explicit readiness
        // recheck or install receipt with a previously-ready projection.
        if (manual.current.inFlight || epoch !== manual.current.epoch) { delay = 1500; return; }
        setStatus(next); setError(''); observe(next);
        if (next.state === 'checking' || next.state === 'staging' || next.state === 'activating') delay = 1_500;
      } catch (failure) {
        if (stopped) return;
        if (manual.current.inFlight || epoch !== manual.current.epoch) { delay = 1500; return; }
        setError(messageOf(failure));
        const transition = restartRef.current;
        if (transition && !transition.terminal) {
          transition.disconnected = true;
          const result = Date.now() - transition.started > 180_000 ? 'timeout' : 'pending';
          if (result === 'timeout') transition.terminal = 'timeout';
          setRestart(result); observationRef.current?.({ build: status?.build, restart: result });
          delay = 1_500;
        }
      } finally { if (!stopped) timer = setTimeout(read, delay); }
    };
    void read();
    return () => { stopped = true; clearTimeout(timer); controller.abort(); };
  }, [client, status?.state]);
  const phase = status?.state === 'staged' ? 'activation' : 'download';
  const readiness = readinessState(status?.readiness, phase);
  const restartUnresolved = restart === 'pending' || restart === 'old' || restart === 'timeout';
  // The manager retains this authority fence even across later readiness
  // projections. Never reinterpret an unresolved handoff as retryable.
  const handoffUnresolved = hasUnresolvedHandoff(status);
  const recoveryUnresolved = restartUnresolved || handoffUnresolved;
  const allowsOperation = !recoveryUnresolved && (readiness === 'ready' || readiness === 'legacy');
  async function refreshReadiness() {
    if (manual.current.inFlight) return;
    manual.current = { epoch: manual.current.epoch + 1, inFlight: true };
    setPending(true); setError('');
    try {
      const next = await client.read<UpdateStatus>('/local/update');
      if (!validState(next)) throw new Error('更新状态无法核实。');
      setStatus(next); observe(next);
    } catch (failure) { setError(messageOf(failure)); }
    finally { manual.current.inFlight = false; setPending(false); }
  }
  async function action(kind: 'check' | 'stage' | 'install') {
    if (manual.current.inFlight || handoffUnresolved || (kind !== 'check' && (!allowsOperation || !status?.offer || error || (kind === 'stage' ? status.state !== 'available' : status.state !== 'staged' || !status.can_activate)))) return;
    if (kind !== 'check' && status?.can_activate && status.offer) { restartRef.current = undefined; setRestart(undefined); setRequestedCommit(status.offer.commit); }
    manual.current = { epoch: manual.current.epoch + 1, inFlight: true };
    setPending(true); setError('');
    try {
      const next = await client.write<UpdateStatus>(`/local/update/${kind}`, kind !== 'check' ? { offer_id: status!.offer!.id } : {}, undefined,
        { 'X-Coordica-Local': '1' }, validState);
      setStatus(next); observe(next);
    } catch (failure) {
      setError(messageOf(failure));
      // Do not repeat an uncertain download request. Read the original local status.
      try { const next = await client.read<UpdateStatus>('/local/update'); if (validState(next)) { setStatus(next); setError(''); observe(next); } } catch { /* retain uncertainty */ }
    } finally { manual.current.inFlight = false; setPending(false); }
  }
  const busy = pending || status?.state === 'checking' || status?.state === 'staging' || status?.state === 'activating';
  const canCheck = !busy && !handoffUnresolved && status?.state !== 'unconfigured';
  const checkedAt = localTime(status?.checked_at);
  const nextCheckAt = localTime(status?.next_check_at);
  const nextManualCheckAt = localTime(status?.next_manual_check_at);
  return <details className="workspace-update">
    <summary className={status?.state === 'available' && !error ? 'status warning' : 'text-button'} aria-label="本机软件更新">
      {status?.state === 'available' && !error ? '发现更新' : '软件更新'}
    </summary>
    <div className="workspace-update-panel" role="status">
      <strong>当前运行：{status?.build.tag ?? '本机程序'}</strong>
      {status?.build.commit && <small>当前提交 {status.build.commit.slice(0, 8)}{!status.build.clean && '（构建身份未确认）'}</small>}
      {checkedAt && <small>最近检查发布渠道：{checkedAt}</small>}
      {nextCheckAt ? <small>下次自动检查：{nextCheckAt}</small> : checkedAt && <small>发布检查受本机限频；当前未报告精确的下次检查时刻。</small>}
      {nextManualCheckAt && status?.next_manual_check_at && Date.now() < Date.parse(status.next_manual_check_at) && <small>手动检查可再次请求：{nextManualCheckAt}</small>}
      {status?.offer && <small>目标版本 {status.offer.tag} · 提交 {status.offer.commit.slice(0, 8)}</small>}
      {status?.state === 'staged' && status.offer && <small>已校验暂存：{status.offer.tag} · {status.offer.commit.slice(0, 8)}（尚未运行）</small>}
      <p>{handoffUnresolved ? status?.message || '安装交接结果未决。' : restart === 'pending' && error ? '程序正在重启，正在自动重连；请勿重复安装。' : restart === 'old' ? '重新连接后仍未看到目标版本。可能已回退或尚未完成，请核对监督器回执。' : restart === 'timeout' ? '重启等待超时，未确认目标版本。请检查健康状态与监督器回执，不要重复安装。' : error || (requestedCommit && status?.build.clean && status.build.commit === requestedCommit ? '已启动目标版本。' : status?.message) || '正在读取本机更新状态…'}</p>
      {handoffUnresolved && <section className="update-readiness" role="alert"><strong>安装交接或保全见证结果未决，不能重试安装</strong><small>当前只允许核对本机运行版本及原监督器回执；保留原程序、数据、待定标记和暂存制品，不重新下载、不强制退出或清除见证。</small><a href={maintenanceURL} target="_blank" rel="noreferrer">联系维护者并核对安全恢复说明 ↗</a></section>}
      {restartUnresolved && <section className="update-readiness" role="alert"><strong>上一轮重启结果尚待确认，暂停再次安装</strong><small>保留原程序、数据备份与监督器回执。先确认实际运行提交和安全回退结果，不清除更新标记、不盲目重启。</small><a href={maintenanceURL} target="_blank" rel="noreferrer">核对失败恢复与旧版维护说明 ↗</a></section>}
      {!handoffUnresolved && requestedCommit && status?.build.clean && status.build.commit === requestedCommit && <small>如需显示新版页面资源，请刷新网页。</small>}
      {status?.staged_offer && status.staged_offer.id !== status.offer?.id && <small>保留已暂存 {status.staged_offer.tag}，直至新制品核验成功。</small>}
      {(status?.state === 'unconfigured' || status?.state === 'staged' && !status.can_activate || status?.failure_code === 'network' || status?.failure_code === 'tls' || status?.failure_code === 'timeout' || status?.failure_code === 'relay_preflight' || ['platform_unpublished','signature','manifest','incompatible','release_unavailable','unpublished','readiness_blocked'].includes(status?.failure_code || '')) && <a href="https://github.com/5intro/Coordica/blob/main/examples/acceptance/UPDATE-CHANNEL.md" target="_blank" rel="noreferrer">更新配置与网络排查说明 ↗</a>}
      {status && (status.state === 'available' || status.state === 'staged') && (!handoffUnresolved || readiness === 'blocked') && <UpdateReadinessDetails readiness={status.readiness} phase={phase} canActivate={status.can_activate}/>}
      {status && <UpdateTrustDetails trust={status.trust} supervisor={status.supervisor} canActivate={status.can_activate}/>}
      <div className="actions">
        <button type="button" className="secondary" disabled={!canCheck} onClick={() => void action('check')}>检查更新</button>
        {status && (status.state === 'available' || status.state === 'staged' || recoveryUnresolved) && <button type="button" className="secondary" disabled={busy} onClick={() => void refreshReadiness()}>{recoveryUnresolved ? '重新核对运行版本' : '重新核对停机准备'}</button>}
        {status?.state === 'available' && !error && <button type="button" className="primary" disabled={busy || !allowsOperation} onClick={() => void action('stage')}>{status.can_activate ? readiness === 'legacy' ? '旧版：下载并尝试重启' : '更新并重启' : '下载并校验'}</button>}
        {status?.can_activate && status.state === 'staged' && !error && <button type="button" className="primary" disabled={busy || !allowsOperation} onClick={() => void action('install')}>{readiness === 'legacy' ? '旧版：尝试安装并重启' : '安装并重启'}</button>}
        {status?.state === 'staged' && <small>{recoveryUnresolved ? '暂存制品仍在；上一轮安装结果未核实。' : '安装与重启尚未执行。'}</small>}
        <a href={maintenanceURL} target="_blank" rel="noreferrer">安全更新、备份与回退说明 ↗</a>
      </div>
    </div>
  </details>;
}
