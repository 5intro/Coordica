import { useEffect,useMemo,useState,type FormEvent,type ReactNode } from 'react';
import type { NodeSnapshot, TestExecution, NodeTestExecutionsPage } from '../../api.generated';
import { messageOf } from '../../api/client';
import { NodeTestsClient, nodeTestsAllowed, nodeTestsSupported, type NodeTest, type NodeTestDraft, type NodeTestPage, type NodeTestCheckRef } from '../../api/nodeTests';
import { Empty, Feedback, Field, Status } from '../../components/ui';
import { WorkspaceRecord, WorkspaceRecordFacts, WorkspaceRecords } from '../../components/WorkspaceRecords';
import { useAction } from '../../hooks/useAction';
import { useRouteField } from '../../hooks/useRouteField';
import { TestWorkspaceTabs } from './TestWorkspaceTabs';
import './catalog.css';
import { TestExecutionList } from './TestExecutionHistory';

function ownTaskIDs(snapshot: NodeSnapshot) {
  return new Set((snapshot.runs??[]).filter(run=>run.node_id===snapshot.node.id).map(run=>run.task_id));
}
function newTest(): NodeTestDraft {
  return {id:'node_test_'+crypto.randomUUID().replaceAll('-',''),task_id:'',name:'',description:'',procedure:'',expected_result:'',enabled:true};
}
function definition(value: NodeTest): NodeTestDraft {
  return {id:value.id,task_id:value.task_id,name:value.name,description:value.description,procedure:value.procedure,
    expected_result:value.expected_result,enabled:value.enabled,run_id:value.run_id,check_name:value.check_name,delivery_id:value.delivery_id};
}
function evidenceLabel(value?: NodeTest) {
  if (value?.evidence?.state==='passed') return '关联检查已通过';
  if (value?.evidence?.state==='failed') return '关联检查失败';
  return '待执行 / 未关联检查';
}

export function RunnerOwnTests({snapshot,stale,receipts,refresh,client:provided}:{
  snapshot:NodeSnapshot;stale:boolean;receipts:ReactNode;refresh:()=>void;client?:NodeTestsClient;
}) {
  const supported=nodeTestsSupported(snapshot);
  const allowed=nodeTestsAllowed(snapshot,'read_own_tests');
  const [receiptID]=useRouteField('testing','id');
  const [tab,setTab]=useRouteField('testing','section',supported?'own':'receipts');
  // A compatibility client must keep its existing receipt display, never call
  // a speculative mutation endpoint. On new Center, definitions are primary
  // except for an exact receipt deep link (including an unavailable receipt).
  const current=supported && !receiptID && (tab==='own'||tab==='executions')?tab:'receipts';
  return <div className="testing-center test-workspace">
    <TestWorkspaceTabs tabs={([['own','我的测试条目'],['executions','真实执行记录'],['receipts','本机检查回执']] as const)}
      selected={current} onChange={id=>setTab(id,id!=='receipts'?['id']:[])}/>
    {!supported && <p className="hold" role="status">当前中心尚未声明 Runner 自主管理测试能力；请更新两端。已有检查回执仍可查看。</p>}
    {current==='receipts'?receipts:!allowed?<Empty title="本机测试权限未启用">已配对且有项目时默认启用，Owner 可在中心关闭或恢复。不会读取其他节点测试或创建未批准执行。</Empty>
      : current==='executions'?<RunnerExecutionHistory key={snapshot.node.id+":"+snapshot.workspace_access?.project_id} snapshot={snapshot} stale={stale} client={provided}/>: <OwnTestCatalog key={snapshot.node.id} snapshot={snapshot} stale={stale} refresh={refresh} client={provided}/>}
  </div>;
}

function RunnerExecutionHistory({snapshot,stale,client:provided}:{snapshot:NodeSnapshot;stale:boolean;client?:NodeTestsClient}) {
 const client=useMemo(()=>provided??new NodeTestsClient(),[provided]);
 const [page,setPage]=useState<NodeTestExecutionsPage>();
 const [items,setItems]=useState<TestExecution[]>();
 const [error,setError]=useState('');
 const [revision,setRevision]=useState(0);
 const [cursor,setCursor]=useState('');
 const [loading,setLoading]=useState(false);
 const allowed=nodeTestsAllowed(snapshot,'read_own_tests');
 useEffect(()=>{
   if(stale||!allowed){setPage(undefined);setItems(undefined);setCursor('');return;}
   const controller=new AbortController();
   setError('');setLoading(true);
   if(!cursor){setPage(undefined);setItems(undefined);}
   void client.readExecutions(snapshot.node.id,cursor,controller.signal).then(value=>{
     if(controller.signal.aborted)return;
     setPage(value);
     setItems(old=>!value.permission.enabled?undefined:[...new Map([...(cursor?old??[]:[]),...(value.executions??[])].map(e=>[e.id,e])).values()]);
   }).catch(e=>{if(!controller.signal.aborted){setError(messageOf(e));setItems(undefined);setPage(undefined);}})
   .finally(()=>{if(!controller.signal.aborted)setLoading(false);});
   return ()=>controller.abort();
 },[client,snapshot.node.id,stale,allowed,revision,cursor]);
 if(stale||!allowed)return <Empty title="当前权限或连接无法核对">已隐藏历史测试记录。</Empty>;
 if(page&&!page.permission.enabled)return <Empty title="本机测试权限未启用"/>;
 const records=items?.filter(e=>e.node_id===snapshot.node.id);
 return <><TestExecutionList runner records={records} error={error} snapshot={{tasks:snapshot.tasks,nodes:[snapshot.node]}}
 onRefresh={()=>{setCursor('');setRevision(v=>v+1);}}/>{page?.next_cursor&&<div className="actions"><p>筛选当前已载入的记录。还有更早的历史可读取。</p><button className="secondary" disabled={loading} onClick={()=>setCursor(page.next_cursor!)}>载入更多历史</button></div>}</>;
}

function OwnTestCatalog({snapshot,stale,refresh,client:provided}:{snapshot:NodeSnapshot;stale:boolean;refresh:()=>void;client?:NodeTestsClient}) {
  const client=useMemo(()=>provided??new NodeTestsClient(),[provided]);
  const [page,setPage]=useState<NodeTestPage>();
  const [revision,setRevision]=useState(0);
  const [loading,setLoading]=useState(false);
  const [error,setError]=useState('');
  const [selected,setSelected]=useState('');
  const [creating,setCreating]=useState(false);
  const [query,setQuery]=useState('');
  const allowed=nodeTestsAllowed(snapshot,'read_own_tests');
  const manage=nodeTestsAllowed(snapshot,'manage_own_tests');
  const nodeID=snapshot.node.id;
  const own=ownTaskIDs(snapshot);
  useEffect(()=>{
    if(!allowed||stale){setPage(undefined);setCreating(false);setSelected('');return;}
    const controller=new AbortController(); setLoading(true);setError('');
    void client.read(nodeID,controller.signal).then(value=>{
      if(!controller.signal.aborted)setPage(value);
    }).catch(error=>{if(!controller.signal.aborted){setPage(undefined);setError(messageOf(error));}})
      .finally(()=>{if(!controller.signal.aborted)setLoading(false);});
    return ()=>controller.abort();
  },[allowed,stale,nodeID,client,revision]);
  const items=!stale&&allowed&&page?.permission.enabled?(page.tests??[]).filter(test=>test.node_id===nodeID&&own.has(test.task_id)):[];
  const shown=items.filter(test=>[test.name,test.description,test.id].join(' ').toLowerCase().includes(query.trim().toLowerCase()));
  const choice=items.find(test=>test.id===selected);
  const canEdit=manage && !!page?.permission.enabled && !stale && !loading;
  function afterSaved(test:NodeTest) {
    setSelected(test.id);setCreating(false);setPage(old=>old&&({...old,tests:[...(old.tests??[]).filter(item=>item.id!==test.id),test]}));
    setRevision(n=>n+1);refresh();
  }
  return <section className="catalog-section" aria-label="我的测试条目">
    <div className="testing-heading"><h2>我的测试条目</h2><div className="actions">
      <button type="button" className="secondary" onClick={()=>setRevision(n=>n+1)} disabled={stale||loading}>刷新本机测试</button>
      <button type="button" className="primary" disabled={!canEdit||!own.size} onClick={()=>{setCreating(true);setSelected('');}}>新增本机测试</button>
    </div></div>
    <p className="muted">编写测试文件请在本人授权的任务工作区中进行，并通过已批准的检查执行；本页维护测试步骤、预期结果及真实检查回执关联，不会运行任意命令。</p>
    <p role="status">{stale?'连接异常；已隐藏上次测试内容，不能编辑。':loading?'正在核对权限与测试记录…':page?.permission.enabled?'本机测试管理已启用；Owner 可关闭，每次保存仍由中心核验。':'当前未获得可核对的测试授权。'}</p>
    {!own.size&&<p>尚无实际领取的任务，不能创建测试。</p>}
    {error&&<Feedback error={error}/>}
    <WorkspaceRecords title="本机测试详情" className="management-layout desktop-pool-layout" browser={<>
      <div className="task-toolbar"><input type="search" aria-label="搜索本机测试" value={query} onChange={e=>setQuery(e.target.value)}/><span className="count">{shown.length} / {items.length}</span></div>
      <section className="panel collection-list" aria-label="本机测试列表">{shown.length?shown.map(test=><WorkspaceRecord key={test.id}
        title={test.name} meta={`v${test.version} · ${test.enabled?evidenceLabel(test):'已停用'}`} selected={choice?.id===test.id}
        onSelect={()=>{setSelected(test.id);setCreating(false);}}/>):<Empty title="尚无本机测试条目"/>}</section>
    </>}>
      {creating&&canEdit?<OwnTestEditor key="new" snapshot={snapshot} initial={newTest()} evidenceRefs={page!.checks} permissionVersion={page!.permission.version} expectedVersion={0} client={client} afterSaved={afterSaved}/>
      :choice?<OwnTestEditor key={`${choice.id}:${choice.version}`} snapshot={snapshot} initial={definition(choice)} original={choice} evidenceRefs={page!.checks}
        permissionVersion={page!.permission.version} expectedVersion={choice.version} client={client} afterSaved={afterSaved} readOnly={!canEdit}/>
      :<div className="panel"><Empty title="选择或新建本机测试">只显示本人实际领取的任务与本机测试。</Empty></div>}
    </WorkspaceRecords>
  </section>;
}

function OwnTestEditor({snapshot,initial,original,evidenceRefs,permissionVersion,expectedVersion,client,afterSaved,readOnly=false}:{
 snapshot:NodeSnapshot;initial:NodeTestDraft;original?:NodeTest;evidenceRefs:NodeTestCheckRef[];permissionVersion:number;expectedVersion:number;
 client:NodeTestsClient;afterSaved:(test:NodeTest)=>void;readOnly?:boolean;
}) {
  const [draft,setDraft]=useState(initial);
  const action=useAction(()=>{});
  const own=ownTaskIDs(snapshot);
  const tasks=(snapshot.tasks??[]).filter(task=>own.has(task.id));
  const ownRuns=new Set((snapshot.runs??[]).filter(run=>run.node_id===snapshot.node.id && run.task_id===draft.task_id).map(run=>run.id));
  const refs=evidenceRefs.filter(ref=>ref.task_id===draft.task_id && ownRuns.has(ref.run_id));
  const refKey=(ref:NodeTestCheckRef)=>JSON.stringify([ref.run_id,ref.delivery_id??'',ref.check_name]);
  const selectedRef=refs.find(ref=>ref.run_id===draft.run_id && (ref.delivery_id??'')===(draft.delivery_id??'') && ref.check_name===draft.check_name);
  const definitionChanged=!!original && ['name','description','procedure','expected_result','task_id'].some(key=>draft[key as keyof NodeTestDraft]!==initial[key as keyof NodeTestDraft]);
  function change(patch:Partial<NodeTestDraft>,invalidate=false) {
    setDraft(value=>({...value,...patch,...(invalidate?{run_id:undefined,check_name:undefined,delivery_id:undefined}:{})}));
  }
  async function save(event:FormEvent) {
    event.preventDefault();
    if(readOnly||action.busy||!own.has(draft.task_id)||!draft.name.trim()||!draft.procedure.trim()||!draft.expected_result.trim())return;
    const body={...draft,name:draft.name.trim(),description:draft.description.trim(),procedure:draft.procedure.trim(),expected_result:draft.expected_result.trim()};
    if(body.run_id && !selectedRef)return;
    await action.execute(async()=>{
      const result=await client.save(snapshot.node.id,permissionVersion,expectedVersion,body);
      afterSaved(result);
    },'本机测试定义已保存；只有中心真实检查回执可证明执行结果。');
  }
  return <form className="panel catalog-detail testing-form" onSubmit={save}>
    <WorkspaceRecordFacts title={original?'本机测试详情':'新增本机测试'}/>
    {original&&<p>定义 v{original.version} · <Status value={original.evidence?.state??'pending'} label={evidenceLabel(original)}/></p>}
    <fieldset disabled={readOnly||action.busy}>
      <Field label="本人实际领取的任务"><select required value={draft.task_id} disabled={!!original} onChange={e=>change({task_id:e.target.value},true)}>
        <option value="">选择本机任务</option>{[...own].filter(id=>!tasks.some(task=>task.id===id)).map(id=><option key={id} value={id}>历史本人任务 · {id.slice(-12)}（正文不可见）</option>)}
        {tasks.map(task=><option key={task.id} value={task.id}>{task.title}</option>)}
      </select></Field>
      <Field label="测试名称"><input required maxLength={200} value={draft.name} onChange={e=>change({name:e.target.value},true)}/></Field>
      <Field label="测试说明"><textarea rows={2} value={draft.description} onChange={e=>change({description:e.target.value},true)}/></Field>
      <Field label="操作步骤 / 测试过程"><textarea rows={4} required value={draft.procedure} onChange={e=>change({procedure:e.target.value},true)}/></Field>
      <Field label="预期结果 / 断言"><textarea rows={3} required value={draft.expected_result} onChange={e=>change({expected_result:e.target.value},true)}/></Field>
      <Field label="启用测试"><input type="checkbox" checked={draft.enabled} onChange={e=>change({enabled:e.target.checked})}/></Field>
      <fieldset disabled={definitionChanged}><legend>关联真实检查回执（可选）</legend>
        {definitionChanged&&<p className="hold">定义已修改；旧关联已清空。保存定义后才能重新关联真实检查。</p>}
        <Field label="真实本机检查回执"><select value={selectedRef?refKey(selectedRef):''} onChange={e=>{
          const ref=refs.find(item=>refKey(item)===e.target.value);
          change({run_id:ref?.run_id,delivery_id:ref?.delivery_id,check_name:ref?.check_name});
        }}><option value="">尚未关联</option>{refs.map((ref,index)=><option key={index} value={refKey(ref)}>
          {ref.source==='node_delivery'?'自主交付':'本机 Run'} · {ref.check_name} · {ref.state==='passed'?'检查通过':'检查失败'} · {ref.commit.slice(0,12)}
        </option>)}</select></Field>
        {draft.run_id&&!selectedRef&&<p className="hold">原关联回执当前无法核对，请明确重新关联后保存。</p>}
      </fieldset>
      <p className="muted">当前无独立即时执行入口。请选择本人任务，在授权工作区编写测试并使用既有批准检查执行，再关联回执。关联检查成功不等于文本步骤全部验收。</p>
      <button className="primary" disabled={!draft.task_id||!draft.name.trim()||!draft.procedure.trim()||!draft.expected_result.trim()||!!draft.run_id&&!draft.check_name}>保存本机测试</button>
    </fieldset>
    {original?.evidence?.run_id&&<details><summary>检查证据</summary><code>{original.evidence.run_id}</code><p>{original.evidence.check_name}</p>{original.evidence.commit&&<code>{original.evidence.commit}</code>}</details>}
    <Feedback {...action}/>
  </form>;
}
