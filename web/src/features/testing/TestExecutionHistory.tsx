import { CheckDiagnostics } from '../../components/CheckDiagnostics';
import { useEffect, useState } from 'react';
import type { Snapshot, TestExecution } from '../../api.generated';
import { ApiClient, messageOf } from '../../api/client';
import { Field, Feedback, time, stateLabel } from '../../components/ui';
import { useRouteField } from '../../hooks/useRouteField';

const sources: Record<string,string> = {
  candidate_validation: '候选自动验证', suite: '独立测试套件', node_delivery: '节点自主测试',
  external_ci: '外部 CI 固定提交引用', run: '运行检查回执', candidate_legacy: '历史候选检查',
};
const results: Record<string,string> = { passed: '测试通过', failed: '测试未通过', unknown: '证据不足，不能判定通过' };
function validExternalURL(record:TestExecution){
 const e=record.external_ci;
 if(!e||!/^https:\/\/github\.com\/[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+\/commit\/[0-9a-f]{40,64}\/checks$/.test(e.url))return undefined;
 return e.url===`https://github.com/${e.repository}/commit/${record.commit}/checks`?e.url:undefined;
}
const dateOf = (r: TestExecution) => r.completed_at || r.observed_at || r.started_at || '';
export function TestExecutionHistory({ client, snapshot, active }: { client: ApiClient; snapshot: Snapshot; active: boolean }) {
  const [records, setRecords] = useState<{project:string|undefined;client:ApiClient;items:TestExecution[]}>();
  const [error,setError] = useState('');
  const [revision,setRevision] = useState(0);
  const fingerprint = JSON.stringify([snapshot.project?.id,(snapshot.runs ?? []).map(r=>[r.id,r.state,r.finished_at,r.check_results,r.test_report]),(snapshot.candidates ?? []).map(c=>[c.id,c.commit,c.checks,c.node_delivery,c.pull_request])]);
  useEffect(()=>{
    if (!active) return;
    let current=true;
    setError('');
    void client.read<TestExecution[]>('/tests/executions').then(value=>{
      if (!current) return;
      if (!Array.isArray(value)) { setError('当前中心尚未提供统一执行记录接口。'); return; }
      setRecords({project:snapshot.project?.id,client,items:value});
    }).catch(e=>{ if(current) { setRecords(undefined); setError(messageOf(e)); } });
    return ()=>{current=false;};
  },[active,client,fingerprint,revision]);
  return <TestExecutionList records={records?.project===snapshot.project?.id&&records?.client===client?records.items:undefined} error={error} onRefresh={()=>setRevision(v=>v+1)} snapshot={snapshot}/>;
}

export function TestExecutionList({ records,error,onRefresh,snapshot,runner=false }: {records?:TestExecution[];error:string;onRefresh:()=>void;snapshot:Pick<Snapshot,'tasks'|'nodes'> & Partial<Pick<Snapshot,'candidates'>>;runner?:boolean}) {
  const [query,setQuery] = useRouteField('testing','executionQuery');
  const [node,setNode] = useRouteField('testing','executionNode');
  const [source,setSource] = useRouteField('testing','executionSource');
  const [result,setResult] = useRouteField('testing','executionResult');
  const [from,setFrom] = useRouteField('testing','executionFrom');
  const [to,setTo] = useRouteField('testing','executionTo');
  const [selected,setSelected] = useRouteField('testing','executionId');
  const taskName=(id:string)=>snapshot.tasks?.find(t=>t.id===id)?.title || id;
  const hostName=(id:string)=>id==='center'?'中心节点':snapshot.nodes?.find(n=>n.id===id)?.name || id || '历史主机未记录';
  const rows=(records??[]).filter(r=>{
    const value=[r.id,r.task_id,taskName(r.task_id),r.node_id,hostName(r.node_id),r.commit,r.suite_id].join(' ').toLowerCase();
    const date=dateOf(r); const ms=Date.parse(date);
    return query.trim().toLowerCase().split(/\s+/).every(x=>value.includes(x)) &&
      (!node || r.node_id===node) && (!source || r.source===source) && (!result || r.result===result) &&
      (!from || Number.isFinite(ms)&&ms>=new Date(from+'T00:00:00').getTime()) &&
      (!to || Number.isFinite(ms)&&ms<new Date(to+'T23:59:59.999').getTime()+1);
  });
  const chosen=rows.find(r=>r.id===selected) ?? (!selected? rows[0]:undefined);
  const exactCandidate=snapshot.candidates?.find(c=>c.id===chosen?.candidate_id && c.commit===chosen?.commit);
  const count=(r:TestExecution)=>(r.checks??[]).filter(c=>c.passed&&c.exit_code===0).length;
  return <section className="testing-section" aria-label="统一真实测试记录">
    <div className="testing-heading"><h2>真实执行记录</h2><button className="secondary" onClick={onRefresh}>刷新记录</button></div>
    <p>真实检查回执，不等同于需求验收或允许合并。检查数量不是断言或测试用例数量。</p>
    <div className="testing-grid">
      <Field label="任务、提交或记录"><input type="search" value={query} onChange={e=>setQuery(e.target.value)} placeholder="任务名称 / 完整或部分 SHA"/></Field>
      <Field label="执行主机"><select value={node} onChange={e=>setNode(e.target.value)}><option value="">全部主机</option>{[...new Set((records??[]).map(r=>r.node_id).filter(Boolean))].map(id=><option key={id} value={id}>{hostName(id)} · {id}</option>)}</select></Field>
      <Field label="测试来源"><select value={source} onChange={e=>setSource(e.target.value)}><option value="">全部来源</option>{Object.entries(sources).map(([id,label])=><option key={id} value={id}>{label}</option>)}</select></Field>
      <Field label="测试结果"><select value={result} onChange={e=>setResult(e.target.value)}><option value="">全部结果</option>{Object.entries(results).map(([id,label])=><option key={id} value={id}>{label}</option>)}</select></Field>
      <Field label="日期从"><input type="date" value={from} onChange={e=>setFrom(e.target.value)}/></Field>
      <Field label="日期至"><input type="date" value={to} onChange={e=>setTo(e.target.value)}/></Field>
    </div>
    <Feedback error={error}/>
    {!records ? <p>{error?'无法获取执行记录。':'读取已有记录…'}</p> : <><p>{rows.length} / {records.length} 条真实记录</p>
      <div className="test-execution-grid"><div className="collection-list" aria-label="真实测试列表">
        {rows.map(r=><button className={chosen?.id===r.id?'test-execution-row selected-record':'test-execution-row'} key={r.id} onClick={()=>setSelected(r.id)} aria-pressed={chosen?.id===r.id}><strong>{taskName(r.task_id)}</strong><small>{sources[r.source]??r.source} · {hostName(r.node_id)} · {r.commit.slice(0,12)||'提交未记录'}</small><span>{r.external_ci? `外部上下文：${r.external_ci.observed_state}（非本地测试）` : `${count(r)} / ${r.checks?.length??0} 检查通过 · ${results[r.result]??r.result}`}</span><small>{dateOf(r)?time(dateOf(r)):'历史执行时间未记录'}</small></button>)}
        {!rows.length&&<p>暂无匹配的真实检查记录。</p>}
      </div>
      {chosen&&<article className="panel testing-run"><h3>{taskName(chosen.task_id)}</h3><p>{sources[chosen.source]??chosen.source} · {hostName(chosen.node_id)}</p><dl className="testing-facts">
        <dt>执行状态</dt><dd>{chosen.execution==='completed'?'已记录静止回执':chosen.execution==='unknown'?'未有完整执行证据':stateLabel(chosen.execution)}</dd>
        <dt>测试结果</dt><dd>{results[chosen.result]??chosen.result} · {count(chosen)}/{chosen.checks?.length??0} 项检查</dd>
        <dt>需求验收</dt><dd>测试记录不等于验收签署。{!runner&&<a href="#testing?section=acceptance">查看验收记录 →</a>}</dd>
        <dt>合并状态</dt><dd>{exactCandidate ? ("固定候选状态："+stateLabel(exactCandidate.state)+"；合并须核对独立门禁。") : "不由本测试记录判定。"}</dd>
        <dt>固定提交</dt><dd><code>{chosen.commit||'未记录'}</code></dd>
        <dt>执行时间</dt><dd>{chosen.started_at?time(chosen.started_at):'开始未记录'} / {chosen.completed_at?time(chosen.completed_at):chosen.observed_at?'回执接收 '+time(chosen.observed_at):'完成时间未记录'}</dd>
      </dl>{chosen.detail&&<p>{chosen.detail}</p>}
      {chosen.external_ci&&<dl className="testing-facts"><dt>外部 CI 来源</dt><dd>{chosen.external_ci.repository} · {chosen.external_ci.context} · App {chosen.external_ci.app_id} / Check {chosen.external_ci.check_id}</dd><dt>观察到的状态</dt><dd>{chosen.external_ci.observed_state}</dd><dt>计算范围</dt><dd>{chosen.external_ci.scope}</dd><dt>原始检查</dt><dd>{validExternalURL(chosen)?<a href={validExternalURL(chosen)} target="_blank" rel="noreferrer">GitHub 固定提交检查</a>:"来源链接待核对"}</dd></dl>}
      <div className="actions"><a href={'#tasks?id='+encodeURIComponent(chosen.task_id)}>关联任务 →</a>{chosen.run_id&&<a href={runner?'#history?id='+encodeURIComponent(chosen.task_id):'#runs?id='+encodeURIComponent(chosen.run_id)}>原运行 →</a>}{!runner&&chosen.candidate_id&&<a href={'#candidates?id='+encodeURIComponent(chosen.candidate_id)}>固定候选 →</a>}</div>
      {(chosen.checks??[]).map((c,i)=><div className="testing-check" key={i}><strong>{c.name}</strong> · {c.passed&&c.exit_code===0?'通过':'未通过'} · 退出码 {c.exit_code} · {c.duration_seconds} 秒<CheckDiagnostics check={c}/><details><summary>原始输出</summary><pre>{c.output|| (runner?'本机历史回执不传输原始日志；请核对原执行记录。':chosen.source==='node_delivery'?'节点原始输出不上传 Center；仅保留授权回执。':'历史未保存输出。')}</pre></details></div>)}</article>}
      </div></>}
  </section>;
}
