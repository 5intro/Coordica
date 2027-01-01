import {useEffect,useState} from 'react';
import type {Candidate,PublicationPolicy,Snapshot,Task} from '../api.generated';
import {ApiClient,messageOf} from '../api/client';
import {nodeIdentity} from './WorkShares';

export type PublicationPreviewSupport={publication_transition_supported?:boolean};
export type PublicationApprovalPreview={
 project_version:number;task_id:string;task_version:number;candidate_id?:string;candidate_version?:number;candidate_commit?:string;
 current_policy:PublicationPolicy;effective_policy:PublicationPolicy;publisher:string;source_node_id?:string;development_node_id?:string;review_node_id?:string;merge_node_id?:string;
 issues?:string[]|null;center_adapter_available:boolean;requires_publication_approval?:boolean;publication_blocked?:boolean;
};

const publisherLabels:Record<string,string>={
 center_git:'Center 直接 Git 发布',center_pr:'Center 创建 PR 并最终发布',node_pr_and_merge:'原主责节点自测、创建 PR 并合并',
 node_pr_center_merge:'原主责节点自测及创建 PR，Center 最终合并（须独立授权与门禁）',review_only:'仅审查，不创建或合并发布',
 unknown:'实际发布主体尚未核实',
};
export const publicationPublisherLabel=(publisher?:string)=>publisherLabels[publisher??'unknown']??'实际发布主体尚未核实';

export function publicationPolicyLabel(policy?:PublicationPolicy|null){
 if(policy?.mode==='review_only')return '只审查，不发布';
 if(!policy||!policy.mode||policy.mode==='git')return '直接 Git';
 if(policy.mode==='github')return policy.delivery_mode==='node'?'GitHub PR · 节点自主交付（旧节点合并）':policy.delivery_mode==='node_center_merge'?'GitHub PR · 成员交付，Center 合并':'GitHub PR · Center 交付';
 return '未知策略（待核验）';
}

export function PublicationGateFacts({policy}:{policy?:PublicationPolicy|null}){
 if(policy?.mode!=='github')return <p>不执行 GitHub 发布检查（不等于任务验收已通过）。</p>;
 return <><p>必需 CI：{(policy.required_checks??[]).join('、')||'未配置'}</p>
  {(policy.review_providers??[]).map((provider,i)=><p key={i}>可信外部审查 {provider.provider} · Actor {provider.actor_id} · App {provider.app_id} · {(provider.kinds??[]).map(k=>provider.check_names?.[k]||k).join('、')}</p>)}</>;
}

export function usePublicationApprovalPreview(client:ApiClient,snapshot:Snapshot&PublicationPreviewSupport,task?:Task,candidate?:Candidate,enabled=true,stale=false){
 const supported=enabled&&snapshot.publication_transition_supported===true;
 const key=JSON.stringify([snapshot.project?.id,snapshot.project?.version,task?.id,task?.version,candidate?.id,candidate?.version,candidate?.commit]);
 const [result,setResult]=useState<{key:string;client:ApiClient;preview?:PublicationApprovalPreview;error?:string}>();
 const [revision,setRevision]=useState(0);
 const path=candidate?'/candidates/'+encodeURIComponent(candidate.id)+'/publication-preview':task?'/tasks/'+encodeURIComponent(task.id)+'/publication-preview':'';
 useEffect(()=>{
  if(!supported||!path||stale)return;
  const abort=new AbortController();
  setResult(undefined);
  client.read<PublicationApprovalPreview>(path,abort.signal).then(p=>{
   if(abort.signal.aborted)return;
   if(!p||p.project_version!==snapshot.project?.version||p.task_id!==(candidate?.task_id??task?.id)||
     (task&&p.task_version!==task.version)||(candidate&&(p.candidate_id!==candidate.id||p.candidate_version!==candidate.version||p.candidate_commit!==candidate.commit))||
     typeof p.publisher!=='string'||!p.current_policy||!p.effective_policy||typeof p.center_adapter_available!=='boolean'){
    setResult({key,client,error:'中心返回的发布责任与当前版本不一致，需重新核对。'});return;
   }
   setResult({key,client,preview:p});
  }).catch(e=>{if(!abort.signal.aborted)setResult({key,client,error:messageOf(e)});});
  return()=>abort.abort();
 },[client,key,path,supported,stale,revision]);
 const observed=result?.key===key&&result.client===client?result:undefined;
 const reload=()=>{setResult(undefined);setRevision(v=>v+1);};
 return {supported,preview:!stale?observed?.preview:undefined,error:observed?.error,stale,reload,ready:!supported||!stale&&Boolean(observed?.preview)};
}

type PreviewState=ReturnType<typeof usePublicationApprovalPreview>;
export function PublicationResponsibility({state,snapshot}:{state:PreviewState;snapshot:Snapshot}){
 if(!state.supported)return null;
 const p=state.preview,nodes=snapshot.nodes??[];
 const identity=(id?:string)=>id==='center'?'Center（中心）':id?nodeIdentity(id,nodes):'尚未指定或核对';
 return <section className="detail-section form-stack" aria-label="实际发布责任">
  <h3>审批前 · 实际发布责任</h3>
  {state.stale?<p className="hold">快照过期；等待当前项目与任务版本核对。</p>:state.error?<p className="hold" role="alert">{state.error} 不根据项目约定推定实际发布主体。</p>:!p?<p>正在核对 Center 实际发布主体、任务授权与交付能力…</p>:<>
   <dl className="facts">
    <dt>项目约定</dt><dd>{publicationPolicyLabel(p.current_policy)}</dd>
    <dt>本任务实际策略</dt><dd>{publicationPolicyLabel(p.effective_policy)}</dd>
    <dt>发布主体</dt><dd>{publicationPublisherLabel(p.publisher)}</dd>
    <dt>原实现节点</dt><dd>{identity(p.source_node_id)}</dd>
    <dt>开发主责</dt><dd>{identity(p.development_node_id)}</dd>
    <dt>独立复核</dt><dd>{identity(p.review_node_id)}</dd>
    <dt>合并责任</dt><dd>{identity(p.merge_node_id)}</dd>
    <dt>中心发布适配器</dt><dd>{p.center_adapter_available?'已报告可用；远端权限和门禁仍需核验':'未报告可用发布适配器，不能据此发布'}</dd>
   </dl>
   {(p.issues??[]).length>0&&<ul className="hold">{p.issues!.map((reason,i)=><li key={i}>{reason}</li>)}</ul>}
   {(p.requires_publication_approval||p.publication_blocked)&&<p className="hold">新发布仍需独立授权；不会沿用旧审批作为迁移后的放行依据。</p>}
   <p className="muted">核对记录：项目 v{p.project_version} · 任务 v{p.task_version}{p.candidate_version!==undefined? ` · 候选 v${p.candidate_version}`:''}。此预览不授予发布或合并权限。</p>
  </>}
  <button className="text-button" type="button" disabled={state.stale} onClick={state.reload}>重新核对发布责任</button>
 </section>;
}
