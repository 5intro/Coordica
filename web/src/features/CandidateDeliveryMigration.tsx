import {useState,type FormEvent} from 'react';
import type {Candidate,ExternalReviewPolicy,PublicationPolicy,Snapshot} from '../api.generated';
import {ApiClient} from '../api/client';
import {Feedback,Field} from '../components/ui';
import {useAction} from '../hooks/useAction';
import {ExternalReviewSettings} from './ExternalReviewSettings';
import {publicationPolicyLabel,PublicationGateFacts,type PublicationPreviewSupport} from './PublicationResponsibility';
import {nodeIdentity} from './WorkShares';

export type CandidateDeliveryMigrationReceipt={
 candidate_id:string;task_id:string;commit:string;main:string;source_run_id:string;node_id:string;
 migration_version:number;state:string;policy:PublicationPolicy;original_policy?:PublicationPolicy|null;
 materialized_digest:string;requires_publication_approval:boolean;
};
type MigrationCandidate=Candidate&{delivery_migration?:CandidateDeliveryMigrationReceipt|null};
type MigrationPreview={
 candidate_id:string;task_id:string;candidate_version:number;task_version:number;project_version:number;commit:string;main:string;source_run_id:string;node_id:string;
 policy:PublicationPolicy;can_migrate:boolean;reason:string;digest:string;migration_version:number;state:string;can_rollback:boolean;requires_publication_approval?:boolean;
};

export function activeDeliveryMigration(candidate:MigrationCandidate){
 const receipt=candidate.delivery_migration;
 return Boolean(receipt?.state==='active'&&receipt.candidate_id===candidate.id&&receipt.task_id===candidate.task_id&&receipt.commit===candidate.commit);
}
export function CandidateDeliveryMigration({candidate,snapshot,client,refresh,stale=false}:{candidate:MigrationCandidate;snapshot:Snapshot&PublicationPreviewSupport;client:ApiClient;refresh:()=>void;stale?:boolean}){
 const receipt=candidate.delivery_migration;
 const active=activeDeliveryMigration(candidate);
 const task=snapshot.tasks?.find(t=>t.id===candidate.task_id),project=snapshot.project;
 const previousPolicy=receipt?.policy??project?.publication;
 const [opened,setOpened]=useState(active);
 const [checks,setChecks]=useState((previousPolicy?.required_checks??[]).join('\n'));
 const [provider,setProvider]=useState<ExternalReviewPolicy|undefined>(previousPolicy?.review_providers?.[0]);
 const [preview,setPreview]=useState<{value:MigrationPreview;key:string}>();
 const [reason,setReason]=useState('');
 const [confirmed,setConfirmed]=useState('');
 const [submitted,setSubmitted]=useState('');
 const action=useAction(refresh);
 if(!snapshot.publication_transition_supported||!project||!task||!candidate.commit||(!receipt&&['landed','cancelled','invalidated'].includes(candidate.state)))return null;
 const policy:PublicationPolicy=active&&receipt?receipt.policy:
  {mode:'github',delivery_mode:'node_center_merge',required_checks:checks.split('\n').map(s=>s.trim()).filter(Boolean),...(provider?{review_providers:[provider]}:{})};
 const policyProvider=policy.review_providers?.[0];
 const names=(policyProvider?.kinds??[]).map(k=>policyProvider?.check_names?.[k]?.trim()??'');
 const invalidPolicy=!policy.required_checks?.length||policy.required_checks.length>32||!!policyProvider&&(!Number.isSafeInteger(policyProvider.actor_id)||policyProvider.actor_id<1||!Number.isSafeInteger(policyProvider.app_id)||policyProvider.app_id<1||!names.length||names.some(n=>!n||n==='coordica/review'||/[\u0000\r\n]/.test(n))||new Set(names).size!==names.length);
 const source=snapshot.runs?.find(r=>r.id===candidate.source_run_id&&r.task_id===candidate.task_id);
 const node=snapshot.nodes?.find(n=>n.id===source?.node_id);
 const key=JSON.stringify([project.id,project.version,task.id,task.version,candidate.id,candidate.version,candidate.commit,receipt?.migration_version,policy,node?.id,node?.revoked,node?.local_center,node?.disabled_new_work,node?.draining,node?.node_delivery_repository,node?.node_center_merge_version]);
 const previewStale=stale||!preview||preview.key!==key;
 const alreadySubmitted=submitted===key;
 const path='/candidates/'+encodeURIComponent(candidate.id)+'/delivery-migration';
 // Keep the stored authority visible independently of the current global project policy.
 async function inspect(event:FormEvent){
  event.preventDefault();
  if(stale||invalidPolicy||action.busy||alreadySubmitted||!task||!project)return;
  setPreview(undefined);setConfirmed('');setReason('');
  await action.execute(async()=>{
   const v=await client.write<MigrationPreview>(path+'/preview',{policy});
   if(!v||v.candidate_id!==candidate.id||v.task_id!==task.id||v.candidate_version!==candidate.version||v.task_version!==task.version||v.project_version!==project.version||
     v.commit!==candidate.commit||v.main!==candidate.main||v.source_run_id!==candidate.source_run_id||v.migration_version!==(receipt?.migration_version??0)||source&&v.node_id!==source.node_id||!v.digest||typeof v.can_migrate!=='boolean'||typeof v.can_rollback!=='boolean'||
     v.policy?.mode!=='github'||v.policy.delivery_mode!=='node_center_merge'||!Array.isArray(v.policy.required_checks))throw new Error('中心返回的候选迁移预览不匹配当前固定版本。');
   setPreview({value:v,key});
  },'候选迁移影响已核对，未派发、未发布。');
 }
 const canConfirm=!!preview&&!previewStale&&!alreadySubmitted&&!invalidPolicy&&confirmed===preview.value.digest&&reason.trim().length>0&&!action.busy;
 async function submit(operation:'migrate'|'rollback'){
  if(!preview||!canConfirm||!(operation==='migrate'?preview.value.can_migrate:preview.value.can_rollback))return;
  if(!window.confirm(operation==='migrate'?'确认将当前固定候选留在原主责节点，重新执行 PR、自测和独立审查？原批准不授权新的发布或合并。':'确认回退尚未执行的候选迁移？仍保留只审查，不恢复旧审批放行。'))return;
  if(await action.execute(()=>client.write<CandidateDeliveryMigrationReceipt>(path,{expected_digest:preview.value.digest,policy,reason:reason.trim(),action:operation}),operation==='migrate'?'已申请固定候选原机迁移；仍需重新核验，不授权合并。':'已申请回退；保留审查材料，不恢复旧发布批准。')){
   setSubmitted(key);setConfirmed('');setReason('');
  }
 }
 return <section className="detail-section form-stack" aria-label="固定候选发布迁移">
  <h3>固定候选发布迁移（原机 PR）</h3>
  <p>保留固定 C、原实现 Run 及审查历史。由 Owner 核对原机、原审批和当前仓库策略后重新授权原机自测及 PR，独立审查仍需重新执行。本版本不会自动合并迁移候选，也不会将 GitHub 外部人工合并自动确认为已集成；Owner 只能在仓库现有权限及全部门禁真实满足时另行核对，不能绕过缺失的检查或评审。</p>
  {receipt&&<div className={active?'hold':'muted'}><p>迁移 v{receipt.migration_version} · {active?'已迁移，需新发布授权':'历史迁移记录（不授予发布权限）'}</p><p>原策略：{publicationPolicyLabel(receipt.original_policy)} → {publicationPolicyLabel(receipt.policy)}</p><p>原机：{nodeIdentity(receipt.node_id,snapshot.nodes??[])} · 固定 C <code>{receipt.commit}</code></p>{receipt.requires_publication_approval&&<p>需要独立的新发布批准；当前版本不提供迁移后的最终合并授权，不使用原特别批准按钮。</p>}</div>}
  <button type="button" className="secondary" onClick={()=>setOpened(v=>!v)}>{opened?'收起候选迁移':'核对原机 PR 迁移'}</button>
  {opened&&<form className="form-stack" onSubmit={inspect}>
   <p>固定提交 <code>{candidate.commit}</code> · 原主线 <code>{candidate.main||'未记录'}</code> · 当前候选 v{candidate.version} · 任务 v{task.version} · 项目 v{project.version}</p>
   {active?<p>已保存目标策略：{publicationPolicyLabel(policy)}。回退对这份已批准迁移进行重新核对，不变更项目策略。</p>:<>
    <p>目标策略：GitHub PR · 原节点自测、创建 PR、重新独立审查。不自动合并。</p>
    <Field label="原机 PR 必需 CI 检查（每行一项）"><textarea rows={3} required value={checks} onChange={e=>setChecks(e.target.value)}/></Field>
    <ExternalReviewSettings value={provider} change={setProvider}/>
   </>}
   {stale&&<p className="hold">当前快照过期；等待中心重新核对。</p>}
   <button type="submit" className="secondary" disabled={stale||invalidPolicy||action.busy||alreadySubmitted}>预览候选迁移与回退</button>
   {preview&&<section aria-label="候选迁移预览">
    <p>{preview.value.can_migrate?'中心报告可申请原机迁移':preview.value.can_rollback?'中心报告可申请回退':'当前不能确认迁移或回退'} · {preview.value.reason}</p>
    <p>原实现节点 {nodeIdentity(preview.value.node_id,snapshot.nodes??[])} · 原 Run <a href={'#runs?id='+encodeURIComponent(preview.value.source_run_id)}>{preview.value.source_run_id}</a></p>
    <p>目标策略 {publicationPolicyLabel(preview.value.policy)} · 候选 v{preview.value.candidate_version} · 任务 v{preview.value.task_version} · 项目 v{preview.value.project_version}</p>
    <PublicationGateFacts policy={preview.value.policy}/>
    {previewStale&&<p className="hold">预览版本或输入变化，请重新预览，不沿用旧确认。</p>}
    {alreadySubmitted&&<p className="muted">本版本请求已提交，等待中心最新状态；不要重复提交。</p>}
    <Field label="候选迁移或回退原因"><textarea rows={2} maxLength={4096} value={reason} onChange={e=>setReason(e.target.value)}/></Field>
    <label className="checkbox"><input type="checkbox" disabled={previewStale||(!preview.value.can_migrate&&!preview.value.can_rollback)||alreadySubmitted} checked={!previewStale&&confirmed===preview.value.digest} onChange={e=>setConfirmed(e.target.checked?preview.value.digest:'')}/>确认已核对固定 C、原机、版本、发布责任与重新审查要求</label>
    {preview.value.can_migrate&&<button type="button" className="primary" disabled={!canConfirm} onClick={()=>void submit('migrate')}>确认原机 PR 迁移</button>}
    {preview.value.can_rollback&&<button type="button" className="secondary" disabled={!canConfirm} onClick={()=>void submit('rollback')}>确认回退迁移（保留只审查）</button>}
   </section>}
   <Feedback {...action}/>
  </form>}
 </section>;
}
