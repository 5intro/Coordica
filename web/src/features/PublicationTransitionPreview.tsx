import type {PublicationPolicy} from '../api.generated';
import {publicationPolicyLabel,publicationPublisherLabel,PublicationGateFacts} from './PublicationResponsibility';

export type PublicationBlocker={kind:string;id:string;reason:string};
export type PublicationTaskImpact={task_id:string;task_version:number;task_title:string;development_node_id?:string;review_node_id?:string;merge_node_id?:string;current_publisher:string;requested_publisher:string;issues?:string[]|null};
export type PublicationCandidateImpact={candidate_id:string;candidate_version:number;task_id:string;state:string;commit:string;approved_commit?:string;current_publisher:string;requested_publisher:string;issues?:string[]|null};
export type PublicationNodeImpact={node_id:string;node_name?:string;local_center:boolean;currently_eligible:boolean;requested_eligible:boolean;issues?:string[]|null};
export type PublicationTransitionPreview={project_version:number;current_policy:PublicationPolicy;requested_policy:PublicationPolicy;digest:string;allowed:boolean;blockers?:PublicationBlocker[]|null;tasks?:PublicationTaskImpact[]|null;candidates?:PublicationCandidateImpact[]|null;nodes?:PublicationNodeImpact[]|null;center_adapter_available:boolean};

function recordLink(kind:string,id:string){
 const route:Record<string,string>={task:'tasks',run:'runs',planning_run:'planning',candidate:'candidates'};
 return route[kind]&&id?<a href={'#'+route[kind]+'?id='+encodeURIComponent(id)}>{id} →</a>:<code>{id||'未关联'}</code>;
}
const blockerLabels:Record<string,string>={project:'项目',task:'任务',run:'执行',planning_run:'规划执行',candidate:'固定候选',intent:'未对账发布意图',node_delivery:'成员交付回执',review_revocation:'审查撤销'};
function Issues({issues}:{issues?:string[]|null}){
 return issues?.length?<ul className="hold">{issues.map((reason,i)=><li key={i}>{reason}</li>)}</ul>:null;
}

export function PublicationTransitionDetails({preview,stale}:{preview:PublicationTransitionPreview;stale:boolean}){
 return <section className="settings-advanced form-stack" aria-label="发布策略变更预览">
   <h3>变更影响预览 · 项目 v{preview.project_version}</h3>
   <p>当前：{publicationPolicyLabel(preview.current_policy)} → 请求：{publicationPolicyLabel(preview.requested_policy)}</p>
   <p>{preview.center_adapter_available?'当前 Center 已报告发布适配器；实际仓库权限和保护仍需核验。':'当前 Center 缺少发布适配器，不会自动改为其他发布主体。'}</p>
   <details><summary>核对变更前后的 CI 与可信外部审查</summary><strong>当前</strong><PublicationGateFacts policy={preview.current_policy}/><strong>请求变更后</strong><PublicationGateFacts policy={preview.requested_policy}/></details>
   {stale&&<p className="hold">原预览不再匹配已核对版本或请求；必须重新预览。</p>}
   <p className={preview.allowed&&!stale?'muted':'hold'}>{preview.allowed&&!stale?'中心允许继续确认此版本变更；正式提交仍需重新核验。':'此预览不可用于确认变更。'}</p>
   {preview.blockers?.length?<div><h4>必须先核对的阻断</h4><ul>{preview.blockers.map((b,i)=><li key={i}>{blockerLabels[b.kind]??'其他待核对对象'} {recordLink(b.kind,b.id)}：{b.reason}</li>)}</ul></div>:<p>未报告变更阻断；不代表仓库或发布门禁已经满足。</p>}
   <h4>节点资格影响 · {preview.nodes?.length??0}</h4>
   {preview.nodes?.length?<ul>{preview.nodes.map(n=><li key={n.node_id}><strong>{n.node_name||n.node_id} · {n.node_id}{n.local_center?'（内置 Center）':''}</strong><p>{n.currently_eligible?'当前可参与':'当前不可参与'} → {n.requested_eligible?'按新策略具备资格':'按新策略不具备资格'}</p>{n.currently_eligible&&!n.requested_eligible&&<p className="hold">会失去领取资格；不会静默改派。</p>}<Issues issues={n.issues}/></li>)}</ul>:<p>未报告受影响节点。</p>}
   <h4>任务影响 · {preview.tasks?.length??0}</h4>
   {preview.tasks?.length?<ul>{preview.tasks.map(t=><li key={t.task_id}><a href={'#tasks?id='+encodeURIComponent(t.task_id)}>{t.task_title||t.task_id} →</a> · v{t.task_version}<p>{publicationPublisherLabel(t.current_publisher)} → {publicationPublisherLabel(t.requested_publisher)}</p><p>开发 {t.development_node_id||'待分配'} · 复核 {t.review_node_id||'待分配'} · 合并 {t.merge_node_id||'沿用策略'}</p><Issues issues={t.issues}/></li>)}</ul>:<p>未报告受影响任务。</p>}
   <h4>候选影响 · {preview.candidates?.length??0}</h4>
   {preview.candidates?.length?<ul>{preview.candidates.map(c=><li key={c.candidate_id}>{recordLink('candidate',c.candidate_id)} · v{c.candidate_version} · {c.state}<p>固定提交 <code>{c.commit||'未生成'}</code>{c.approved_commit&&<> · 旧批准 <code>{c.approved_commit}</code>（不自动转为新发布授权）</>}</p><p>{publicationPublisherLabel(c.current_publisher)} → {publicationPublisherLabel(c.requested_publisher)}</p><Issues issues={c.issues}/></li>)}</ul>:<p>未报告受影响候选；不会自动迁移历史材料。</p>}
 </section>;
}
