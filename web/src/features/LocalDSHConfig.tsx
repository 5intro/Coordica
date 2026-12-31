import { useEffect, useRef, useState } from 'react';
import type { LocalClient, LocalDSHCLI } from '../api/localClient';
import { Feedback, Field } from '../components/ui';
import { dshDiscoveryLabel, dshSourceLabel } from './DSHDiscovery';

export function LocalDSHConfig({ client, refresh }: { client: LocalClient; refresh: () => void }) {
  const [opened,setOpened] = useState(false);
  const [state,setState] = useState<LocalDSHCLI>();
  const [executable,setExecutable] = useState('');
  const [busy,setBusy] = useState(false);
  const [error,setError] = useState('');
  const [notice,setNotice] = useState('');
  const inFlight = useRef(false);
  const polls = useRef(0);
  const [dirty,setDirty] = useState(false);
  async function read(first=false) {
    if(inFlight.current) return;
    if(first) polls.current=0;
    inFlight.current=true;setBusy(true);setError('');
    try {
      const result=await client.dshCli();
      setState(result);
      if(first || !dirty) {setExecutable(result.override);setDirty(false);}
    } catch {
      setState(undefined);
      setError('无法读取本机 DSH CLI 配置。此项仅限支持该接口的本机 Runner；核对运行版本后刷新。');
    } finally {inFlight.current=false;setBusy(false);}
  }
  async function save(next:string) {
    if(!state?.can_configure || inFlight.current) return;
    inFlight.current=true;polls.current=0;setBusy(true);setError('');setNotice('');
    try {
      const result=await client.configureDSHCLI(next);
      setState(result);setExecutable(result.override);setDirty(false);
      setNotice(result.status==='pending'?'请求已受理，等待本机重测；正在读取实际结果，也可手动刷新。':'已取得本机配置回执，请核对探测结果。');
      refresh();
    } catch {
      setState(undefined);
      setError('本机配置请求未确认。可能有运行或停止待核对，亦可能路径不受支持。先刷新实际保存状态，不会自动重试或切换入口。');
    } finally {inFlight.current=false;setBusy(false);}
  }
  // Only read back the local receipt while the explicitly requested probe is
  // pending; never repeat a configuration mutation or keep an unbounded poll.
  useEffect(() => {
    if(!opened || busy || state?.status !== 'pending' || polls.current >= 20) return;
    const timer=window.setTimeout(()=>{ polls.current++; void read(); },1500);
    return ()=>window.clearTimeout(timer);
  }, [opened,busy,state,dirty]);
  if(!opened) return <button type="button" className="secondary" onClick={()=>{setOpened(true);void read(true);}}>本机 DSH CLI 设置</button>;
  return <section className="panel form-stack" aria-label="本机 DSH CLI 设置">
    <h3>本机 DSH CLI 设置</h3>
    <p>只影响此 Runner 本机 CLI 发现；不改变调度、模型和任务归属。手动指定无效时保留配置，不自动回退。</p>
    {state && <>
      <p>本机已保存手动入口：<code>{state.override || '未指定'}</code></p>
      <p>当前解析入口：<code>{state.resolved_path || '尚未找到'}</code></p>
      <p>来源：{dshSourceLabel(state.source)}</p>
      <p>{state.status === 'pending' ? (polls.current >= 20 ? '本机重测仍等待回执，请手动刷新核对' : '本机重测等待回执') : dshDiscoveryLabel(state.code)}</p>
      {!state.can_configure && <p className="hold">本机忙碌或尚未确认停止；不允许修改入口或启动重测。</p>}
      <Field label="手动 CLI 绝对路径（仅本机）" hint="请输入确定的 CLI 文件路径；不会执行任意参数或目录。">
        <input value={executable} disabled={!state.can_configure || busy} placeholder="C:\\…\\dsh.exe" onChange={e=>{setExecutable(e.target.value);setDirty(true);}}/>
      </Field>
      <div className="actions">
        <button type="button" disabled={!state.can_configure || busy || !executable.trim()} onClick={()=>void save(executable)}>保存手动入口并重测</button>
        <button type="button" disabled={!state.can_configure || busy || dirty} onClick={()=>void save(state.override)}>按当前配置重新探测</button>
        <button type="button" disabled={!state.can_configure || busy || !state.override} onClick={()=>void save('')}>明确清除手动入口并重测</button>
      </div>
    </>}
    <Feedback error={error} notice={notice}/>
    <button type="button" disabled={busy} onClick={()=>void read(!state)}>刷新本机配置与探测结果</button>
  </section>;
}
