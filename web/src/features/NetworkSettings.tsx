import { useState } from 'react';
import { ApiClient, messageOf } from '../api/client';
import type { RepositoryNetworkIssue } from '../api.generated';
import { time } from '../components/ui';

const components = ['UPDATE','GIT','MODEL','SANDBOX'] as const;
type Component = typeof components[number];
type Profile = {mode: 'inherit'|'custom'|'direct'; origin?: string; no_proxy?: string};
type View = {component: Component; saved: Profile; active_mode:string; source:string; configured:boolean; valid:boolean};
type ProbeResult={component:Component;stage:string;code:string;checked_at:string};
 type NetworkStatus = {revision:string; restart_required:boolean; profiles: View[]};
const names:Record<Component,string>={UPDATE:'软件更新器',GIT:'Git 仓库访问',MODEL:'Agent 模型网络',SANDBOX:'原生沙箱进程'};
const initial:Profile={mode:'inherit'};

export function NetworkSettings({client}:{client?:ApiClient}) {
  const [local]=useState(()=>new ApiClient(''));
  const transport=client??local;
  const [status,setStatus]=useState<NetworkStatus>();
  const [draft,setDraft]=useState<Partial<Record<Component,Profile>>>({});
  const [busy,setBusy]=useState(false);
  const [error,setError]=useState('');
  const [probes,setProbes]=useState<Partial<Record<Component,ProbeResult>>>({});
  function apply(value: NetworkStatus) {
    if (typeof value?.revision !== 'string' || value.profiles?.length !== 4 || !components.every(c=>value.profiles.some(p=>p.component===c))) throw new Error('本机网络配置契约不兼容。');
    setStatus(value);
    setDraft(Object.fromEntries(value.profiles.map(p=>[p.component,p.saved])));
  }
  async function load() {
    setBusy(true);setError('');
    try {apply(await transport.read<NetworkStatus>('/local/network'));}
    catch(cause){setError(messageOf(cause));}
    finally {setBusy(false);}
  }
  function change(component:Component,patch:Partial<Profile>) {
    setDraft(old=>({...old,[component]:{...(old[component]??initial),...patch}}));
  }
  async function probe(component:Component) {
    if(busy)return;setBusy(true);setError('');
    try {const result=await transport.write<ProbeResult>('/local/network/probe',{component},undefined,{'X-Coordica-Local':'1'});if(result.component!==component)throw new Error('检测回执不匹配');setProbes(old=>({...old,[component]:result}));}
    catch(cause){setError(messageOf(cause));}finally{setBusy(false);}
  }
  async function save() {
    if (!status || busy) return;
    setBusy(true);setError('');
    try {
      const profiles=Object.fromEntries(components.map(c=>{const p=draft[c]??initial;return [c,p.mode==='custom'?p:{mode:p.mode}];}));
      apply(await transport.write<NetworkStatus>('/local/network',{expected_revision:status.revision,settings:{profiles}},undefined,{'X-Coordica-Local':'1'}));
    } catch(cause){setError(messageOf(cause));}
    finally {setBusy(false);}
  }
  return <section className="settings-group" aria-label="本机网络配置">
    <h2>网络与代理</h2><p>四类网络独立配置。继承本机标准代理、独立代理或直连；专用启动环境变量优先。代理凭据请在本机环境中配置，不要填入界面。</p>
    <div className="actions"><button className="secondary" disabled={busy} onClick={()=>void load()}>{status?'重新读取配置':'读取网络配置'}</button></div>
    {error&&<p role="alert">{error}</p>}
    {status&&<><p className="muted">网络配置有效不代表实际已经联网；沙箱继承情况与文件隔离结果分别核验。</p>
      {status.restart_required&&<p className="hold">已保存；等本机任务空闲后手动重启客户端生效，不改变在途任务或配对。</p>}
      {status.profiles.map(view=>{const c=view.component,p=draft[c]??initial;return <div className="settings-row" key={c}>
        <div><strong>{names[c]}</strong><small>当前：{view.source==='environment'?'专用启动环境':view.source==='saved'?'本机已生效配置':view.source==='legacy_shared'?'旧版共享配置':'继承本机环境'} · {view.valid?(view.configured?'已设代理':'未设代理'):'配置无效'}</small><button className="secondary" disabled={busy} onClick={()=>void probe(c)}>检测{names[c]}</button>{probes[c]&&<p role="status">{probes[c]!.stage==='native_sandbox_https'?'实际原生沙箱 HTTPS':'宿主 HTTPS 传输（不代表 Git 认证或模型登录）'} · {({transport_reached:'可达',tls:'TLS 证书校验失败',proxy_auth:'代理认证失败',proxy:'代理不可用',network:'连接失败',proxy_or_network:'代理或网络连接失败',timeout:'超时',unsupported:'本机不支持此探测',configuration:'配置无效',remote_or_proxy_error:'远端或代理异常'} as Record<string,string>)[probes[c]!.code]??probes[c]!.code} · {time(probes[c]!.checked_at)}</p>}</div>
        <div><label>{names[c]}模式 <select value={p.mode} disabled={busy} onChange={e=>{const mode=e.target.value as Profile['mode'];change(c,{mode,origin:'',no_proxy:''});}}><option value="inherit">继承</option><option value="custom">独立代理</option><option value="direct">直连</option></select></label>
        {p.mode==='custom'&&<><label>{names[c]}代理地址 <input value={p.origin??''} disabled={busy} onChange={e=>change(c,{origin:e.target.value})} placeholder="http://127.0.0.1:7890"/></label><label>{names[c]}不代理地址 <input value={p.no_proxy??''} disabled={busy} onChange={e=>change(c,{no_proxy:e.target.value})}/></label></>}</div>
      </div>;})}
      <button className="primary" disabled={busy} onClick={()=>void save()}>保存网络配置</button>
    </>}
  </section>;
}

export function RepositoryNetworkStatus({issue,client,refresh}:{issue:RepositoryNetworkIssue;client?:ApiClient;refresh?:()=>void}){
 const [busy,setBusy]=useState(false),[error,setError]=useState('');
 async function retry(){if(!client)return;setBusy(true);setError('');try{await client.write('/repository-network/retry',{});refresh?.();}catch(cause){setError(messageOf(cause));}finally{setBusy(false);}}
 const stages:Record<string,string>={claim_baseline:'派发前拉取仓库',candidate_prepare:'固定候选准备',manual_check:'手动检测'};
 return <section className="panel" aria-label="仓库网络故障">
   <h3>仓库网络待恢复</h3><p>{issue.message}</p><p>失败阶段：{stages[issue.stage]??'仓库访问'} · {issue.operation==='clone'?'初次克隆':issue.operation==='fetch'?'拉取远端':issue.operation==='ls-remote'?'核对远端':issue.operation==='network'?'网络配置':'仓库操作'} · 尝试 {issue.failures} 次</p><p>最后尝试 {time(issue.last_attempt)}；下次自动重试 {time(issue.retry_at)}</p>
   <small>保留原任务及候选，不重新开发。待网络恢复后继续执行。若修改了本机凭据文件，先按原数据目录重启使用该凭据的客户端。</small>
   {client?<div className="actions"><button className="secondary" disabled={busy} onClick={()=>void retry()}>重新检测 Git 仓库</button></div>:<p>请联系中心 Owner 核对仓库网络配置。</p>}{error&&<p role="alert">{error}</p>}
 </section>;
}
