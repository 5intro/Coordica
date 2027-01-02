import { useEffect, useMemo, useState } from 'react';
import type { TestSourceEntry, TestSourceFile, TestSourceIndex, SourceCaseVerificationRequest, Task } from '../../api.generated';
import { messageOf } from '../../api/client';
import { Feedback, Field, time } from '../../components/ui';
import type { TestingProps } from '../Testing';
import { useRouteField } from '../../hooks/useRouteField';
import './source-explorer.css';

const full = (sha: string) => /^(?:[a-f0-9]{40}|[a-f0-9]{64})$/.test(sha) && !/^0+$/.test(sha);
const labels: Record<string,string> = {
  passed:'通过（最近可核验报告）', failed:'失败（实际报告）', skipped:'跳过',
  unrun:'未有用例回执', unreported:'仅发现文件', incomplete_suite:'通过但执行未完整通过',
  environment_error:'报告环境错误',
};
const marker = (e:TestSourceEntry) => ({passed:'✓',failed:'×',skipped:'–',environment_error:'!',incomplete_suite:'!',unrun:'○',unreported:'▤'}[e.state]??'○');
function validIndex(v:TestSourceIndex,commit:string) {
  return v?.commit===commit && Array.isArray(v.entries) && v.entries.length<=2500 &&
    v.entries.every(x=>typeof x.id==='string'&&typeof x.path==='string'&&typeof x.name==='string'&&typeof x.state==='string'&&Number.isSafeInteger(x.line)&&x.line>=1);
}

export function SourceExplorer({snapshot,client,refresh,active=true}:TestingProps&{active?:boolean}) {
  const choices=useMemo(()=>[...new Map([
    ...[...(snapshot.candidates??[])].sort((a,b)=>b.created_at.localeCompare(a.created_at)).filter(v=>full(v.commit)).map(v=>[v.commit, snapshot.tasks?.find(t=>t.id===v.task_id)?.title||'固定候选'] as const),
    ...[...(snapshot.runs??[])].sort((a,b)=>b.started_at.localeCompare(a.started_at)).filter(v=>full(v.test_report?.commit??'')).map(v=>[v.test_report!.commit,'历史验证'] as const),
    ...(snapshot.initialization?.source_sha&&full(snapshot.initialization.source_sha)?[[snapshot.initialization.source_sha,'初始化固定基线'] as const]:[]),
  ]).entries()], [snapshot.candidates,snapshot.tasks,snapshot.runs,snapshot.initialization?.source_sha]);
  const [commit,setCommit]=useRouteField('testing','sourceCommit',choices[0]?.[0]??'');
  const [input,setInput]=useState(commit);
  const [selected,setSelected]=useRouteField('testing','sourceCase');
  const [index,setIndex]=useState<TestSourceIndex>();
  const [source,setSource]=useState<TestSourceFile>();
  const [error,setError]=useState('');
  const [sourceError,setSourceError]=useState('');
  const [loading,setLoading]=useState(false);
  const [revision,setRevision]=useState(0);
  const [query,setQuery]=useRouteField('testing','sourceFilter');
  const [state,setState]=useState('');
  const [showAll,setShowAll]=useState(false);
  useEffect(()=>{setInput(commit)},[commit]);
  useEffect(()=>{
    setIndex(undefined);setSource(undefined);setError('');
    if(!active||!full(commit))return;
    const c=new AbortController();setLoading(true);
    void client.read<TestSourceIndex>('/tests/source-index?'+new URLSearchParams({commit}),c.signal).then(value=>{
      if(c.signal.aborted)return;
      if(!validIndex(value,commit))throw new Error('中心没有返回可核验的固定测试清单；请使用已有测试条目或刷新。');
      setIndex(value);
    }).catch(e=>{if(!c.signal.aborted)setError(messageOf(e))}).finally(()=>{if(!c.signal.aborted)setLoading(false)});
    return ()=>c.abort();
  },[active,client,commit,revision,snapshot.project?.id]);
  const current=index?.commit===commit?index:undefined;
  const entries=current?.entries??[];
  const filtered=entries.filter(e=>[e.name,e.path,e.external_id].join(' ').toLowerCase().includes(query.trim().toLowerCase())&&(!state||e.state===state));
  const choice=filtered.find(e=>e.id===selected)??(!selected?filtered[0]:undefined);
  const path=choice?.path??'';
  useEffect(()=>{
    setSource(undefined);setSourceError('');setShowAll(false);
    if(!active||!path||!full(commit))return;
    const c=new AbortController();
    void client.read<TestSourceFile>('/tests/source-file?'+new URLSearchParams({commit,path}),c.signal).then(value=>{
      if(c.signal.aborted)return;
      if(value?.commit!==commit||value.path!==path||typeof value.text!=='string'||value.text.length>262144||!/^[a-f0-9]{64}$/.test(value.digest))throw new Error('源码标识或内容与所选版本不符。');
      setSource(value);
    }).catch(e=>{if(!c.signal.aborted)setSourceError(messageOf(e))});
    return ()=>c.abort();
  },[active,client,commit,path,revision,snapshot.project?.id]);
  const groupMap=new Map<string,TestSourceEntry[]>();
  for(const e of filtered){const rows=groupMap.get(e.path)??[];rows.push(e);groupMap.set(e.path,rows)}
  const groups=[...groupMap.entries()];
  const observed = entries.filter(e=>e.evidence);
  const cases=entries.filter(e=>e.kind!=='file');
  const shownSource=source?.commit===commit&&source.path===path?source:undefined;
  function choose(value:string){setCommit(value,['sourceCase']);setInput(value);setSelected('',[],'replace')}
  return <section className="source-explorer" aria-label="测试资源管理器">
    <div className="explorer-bar"><div><h2>测试资源管理器</h2><span className="muted">固定提交中的测试文件、用例与已保存的真实证据</span></div>
      <button type="button" className="secondary" onClick={()=>setRevision(n=>n+1)} disabled={loading||!full(commit)}>刷新清单</button></div>
    <div className="explorer-metrics" aria-label="测试清单概览">
      <div><span>发现用例</span><strong>{current?cases.length:'—'}</strong></div>
      <div><span>最近报告通过</span><strong>{current?observed.filter(e=>e.state==='passed').length:'—'}</strong></div>
      <div><span>失败 / 环境异常</span><strong>{current?observed.filter(e=>e.state==='failed'||e.state==='environment_error').length:'—'}</strong></div>
      <div><span>未获用例回执</span><strong>{current?cases.filter(e=>!e.evidence||e.state==='unrun'||e.state==='unreported').length:'—'}</strong></div>
      <div><span>仅文件识别</span><strong>{current?entries.filter(e=>e.kind==='file').length:'—'}</strong></div>
    </div>
    <div className="explorer-filters">
      <Field label="固定源码版本"><select value={choices.some(([sha])=>sha===commit)?commit:''} onChange={e=>{if(e.target.value)choose(e.target.value)}}><option value="">选择已记录候选 / 验证 / 基线</option>{choices.map(([sha,title])=><option key={sha} value={sha}>{title} · {sha.slice(0,12)}</option>)}</select></Field>
      <form className="explorer-sha" onSubmit={e=>{e.preventDefault();if(full(input))choose(input)}}>
        <Field label="完整提交 SHA"><input value={input} onChange={e=>setInput(e.target.value.trim().toLowerCase())} placeholder="40 / 64 位完整提交" /></Field>
        <button className="secondary" disabled={!full(input)||loading}>查看版本</button>
      </form>
    </div>
    {error&&<Feedback error={error}/>}
    {loading&&<p role="status">正在读取中心保留的固定源码…</p>}
    {!commit&&<p>先选择一个固定开发候选或历史验证版本。没有固定素材时继续使用「测试条目」及「执行记录」。</p>}
    {current&&<><p className="muted">仅表示本次清单和历史真实报告，不是全部需求覆盖或合并授权。受保护、凭据相关文件不展示。Go 声明按 AST 识别；JS/Python 仅在结构化报告确定文件后展示用例，否则显示测试文件。</p>
      {(current.truncated||current.omitted_files>0)&&<p className="hold">部分源码超出限制或为非普通文件，当前清单不完整，遗漏文件 {current.omitted_files}。</p>}
      <div className="explorer-layout">
        <aside className="explorer-tree panel" aria-label="测试文件与用例树">
          <input type="search" aria-label="搜索测试文件或用例" placeholder="搜索文件 / 用例" value={query} onChange={e=>setQuery(e.target.value)}/>
          <select aria-label="筛选用例结果" value={state} onChange={e=>setState(e.target.value)}><option value="">全部状态</option>{Object.entries(labels).map(([key,label])=><option key={key} value={key}>{label}</option>)}</select>
          {groups.map(([file,items])=><details key={file} open={items?.some(e=>e.id===choice?.id)||undefined}><summary title={file}><strong>{file.split('/').pop()}</strong><small>{items?.length??0}</small></summary><span className="explorer-path">{file}</span>{items?.map(e=><button type="button" className="explorer-entry" key={e.id} aria-pressed={choice?.id===e.id} onClick={()=>setSelected(e.id)}><span className={'case-state '+e.state}>{marker(e)}</span><span>{e.name}</span><small>{e.kind==='file'?'文件':e.line}</small></button>)}</details>)}
          {!filtered.length&&<p>暂无匹配条目。</p>}
        </aside>
        <article className="panel explorer-detail">
          {choice?<><div className="explorer-title"><h3>{choice.name}</h3><span className={'case-state '+choice.state}>{choice.state==='unrun'&&choice.evidence?'未匹配 / 未执行':labels[choice.state]??'状态未知'}</span></div>
            <p className="explorer-path">{choice.path}:{choice.line}</p><p><code>{commit.slice(0,12)}</code> · {choice.kind==='go_test'?'源码声明':choice.kind==='reported_case'?'结构化执行报告':'测试文件（不是已发现单项用例）'}</p>
            {choice.external_id&&<small>{choice.external_id}</small>}
            {choice.evidence&&(choice.state==='unrun'||choice.state==='unreported')&&<p className="hold">检查已返回，但没有所选用例的完整执行证据；不计为通过。</p>}
            {choice.evidence?<dl className="testing-facts"><dt>实际执行节点</dt><dd>{snapshot.nodes?.find(n=>n.id===choice.evidence?.node_id)?.name??choice.evidence.node_id}</dd><dt>检查</dt><dd>{choice.evidence.check_name}</dd><dt>报告时间</dt><dd>{choice.evidence.completed_at?time(choice.evidence.completed_at):'未记录'}</dd><dt>任务</dt><dd><a href={'#tasks?id='+encodeURIComponent(choice.evidence.task_id)}>{snapshot.tasks?.find(t=>t.id===choice.evidence?.task_id)?.title??'查看关联任务'}</a></dd><dt>历史证据</dt><dd><a href={'#testing?section=records&executionId='+encodeURIComponent(choice.evidence.execution_id)}>查看原始执行记录 →</a></dd></dl>:<p>尚无对应固定版本的真实用例报告。旧节点或普通检查只有命令级回执，不会被计为用例通过。</p>}
            <SourceCaseRun key={choice.id+commit} choice={choice} commit={commit} snapshot={snapshot} client={client} refresh={refresh}/><a href={'#testing?section=cases&sourcePath='+encodeURIComponent(choice.path)+'&sourceName='+encodeURIComponent(choice.name)+'&sourceExternal='+encodeURIComponent(choice.external_id??'')+'&sourceReport='+(choice.kind==='reported_case'?'junit':'go-json')}>新增关联测试条目 →</a>
          </>:<p>选择一个测试用例或文件。</p>}
        </article>
        <article className="panel explorer-source" aria-label="固定版本测试源码">{choice?<><div className="explorer-bar"><h3>测试源码</h3>{shownSource&&<button className="secondary" onClick={()=>setShowAll(v=>!v)}>{showAll?'仅查看用例':'查看完整文件'}</button>}</div>
          {sourceError?<Feedback error={sourceError}/>:shownSource?<><p className="explorer-path">{shownSource.path} · {shownSource.digest.slice(0,12)}</p>{shownSource.redacted&&<p className="hold">已脱敏显示；摘要对应原始固定文件。</p>}<SourceCode file={shownSource} choice={choice} all={showAll}/></>:<p>正在获取固定源码…</p>}</>:<p>选择条目后显示对应源码。</p>}</article>
      </div></>}
  </section>;
}

function SourceCode({file,choice,all}:{file:TestSourceFile;choice:TestSourceEntry;all:boolean}){
  const lines=file.text.split('\n'); const [page,setPage]=useState(0);
  const base = all?0:Math.max(0,choice.line-8);
  const end = all?lines.length:Math.min(lines.length,Math.max(choice.end_line+6,base+40));
  const pages=Math.max(1,Math.ceil((end-base)/300));const p=Math.min(page,pages-1);
  useEffect(()=>setPage(0),[file.path,choice.id,all]);
  const start=base+p*300;
  return <><div className="source-page"><small>第 {start+1}–{Math.min(end,start+300)} 行 / 共 {lines.length} 行</small>{pages>1&&<div><button className="secondary" disabled={p===0} onClick={()=>setPage(p-1)}>上一段</button><button className="secondary" disabled={p+1===pages} onClick={()=>setPage(p+1)}>下一段</button></div>}</div><pre className="source-code"><code>{lines.slice(start,Math.min(end,start+300)).map((line,i)=><span className={'source-line'+(start+i+1>=choice.line&&start+i+1<=choice.end_line?' target-line':'')} key={start+i}><span className="line-no" aria-hidden="true">{start+i+1}</span><span>{colorLine(line||' ')}</span></span>)}</code></pre></>;
}

function SourceCaseRun({choice,commit,snapshot,client,refresh}: Pick<TestingProps,'snapshot'|'client'|'refresh'>&{choice:TestSourceEntry;commit:string}){
  const [selected,setSelected]=useState('');
  const [busy,setBusy]=useState(false);
  const [error,setError]=useState('');
  const [task,setTask]=useState<Task>();
  const options=(snapshot.test_suites??[]).filter(s=>s.enabled).flatMap(s=>(s.checks??[]).filter(c=>/(?:^|[\\/])go(?:\.exe)?$/i.test(c.command)&&c.args?.[0]==='test'&&c.args?.includes('-json')).map(c=>({suite:s,check:c,key:JSON.stringify([s.id,s.version,c.name])})));
  const selection=options.find(v=>v.key===selected);
  async function execute(){
    if(!selection||busy||choice.kind!=='go_test')return;
    setBusy(true);setError('');setTask(undefined);
    try{
      const body:SourceCaseVerificationRequest={commit,path:choice.path,case_id:choice.id,suite_id:selection.suite.id,suite_version:selection.suite.version,check_name:selection.check.name};
      const value=await client.write<Task>('/tests/source-case/run',body);
      if(!value?.id||!value.verification||value.verification.commit!==commit)throw new Error('未收到一致的验证任务回执，请先查询任务池。');
      setTask(value);refresh();
    }catch(e){setError(messageOf(e))}finally{setBusy(false)}
  }
  return <div className="explorer-run"><h4>执行测试</h4>{choice.kind==='go_test'&&options.length>0?<><Field label="选择已注册 Go 检查"><select value={selected} onChange={e=>setSelected(e.target.value)}><option value="">选择套件与检查</option>{options.map(o=><option key={o.key} value={o.key}>{o.suite.name} · {o.check.name}</option>)}</select></Field><p className="muted">中心执行固定提交的单项诊断，禁用 Go 测试缓存；可能执行包初始化及 TestMain。不会替代完整套件或需求验收。{snapshot.project?.paused?'项目当前暂停，将仅排队。':''}</p><button className="primary" disabled={!selection||busy} onClick={()=>void execute()}>{busy?'正在创建…':'运行此 Go 用例'}</button></>:<p>当前用例没有可安全缩窄的已注册检查。</p>}
    {error&&<Feedback error={error}/>}
    {task&&<p role="status">验证任务已创建，<a href={'#tasks?id='+encodeURIComponent(task.id)}>查看任务 →</a></p>}
    <p><a href="#testing?section=execution">执行完整注册套件 →</a></p></div>
}

function colorLine(line:string){
  const parts=line.split(/(\/\/.*|#.*|"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|\b(?:func|def|class|import|package|return|if|else|for|test|expect|assert|const|let|var|true|false|True|False|None|nil)\b)/g);
  return parts.map((text,i)=>i%2===0?text:<span key={i} className={text.startsWith('//')||text.startsWith('#')?'syntax-comment':text.startsWith('"')||text.startsWith("'")?'syntax-string':'syntax-keyword'}>{text}</span>);
}
