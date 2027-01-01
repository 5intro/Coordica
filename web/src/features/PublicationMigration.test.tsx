import {fireEvent,render,screen,waitFor} from '@testing-library/react';
import {expect,it,vi} from 'vitest';
import type {Candidate,Project,PublicationPolicy,Snapshot,Task} from '../api.generated';
import {ApiClient} from '../api/client';
import {centerProject,centerSnapshot} from '../test/connectionInfo';
import {localTask,localRun,nodeSnapshot} from '../test/nodeSnapshot';
import {Settings} from './Settings';
import {Tasks} from './Tasks';
import {Candidates} from './Candidates';
import type {PublicationTransitionPreview} from './PublicationTransitionPreview';
import type {PublicationApprovalPreview,PublicationPreviewSupport} from './PublicationResponsibility';
import type {CandidateDeliveryMigrationReceipt} from './CandidateDeliveryMigration';

const project:Project={...centerProject,version:5,paused:true,publication:{mode:'git',required_checks:[]}};
const task:Task={...localTask,version:6,state:'awaiting_integration',current_run_id:'',current_candidate_id:'c-fixed'};
const run={...localRun,id:'source-fixed',task_id:task.id,node_id:nodeSnapshot.node.id,state:'succeeded',quiescent:true};
const candidate:Candidate={id:task.current_candidate_id,version:8,task_id:task.id,source_run_id:run.id,baseline_version:1,baseline_digest:'fixture',authorization_version:1,policy_version:1,
 base:'aa',head:'bb',main:'aa',commit:'cc',state:'ready_to_land',protected:true,approved_commit:'cc',detail:'',checks:[],created_at:''};
const snapshot:Snapshot&PublicationPreviewSupport={...centerSnapshot,project,tasks:[task],candidates:[candidate],runs:[run],nodes:[{...nodeSnapshot.node,local_center:true}],publication_transition_supported:true,node_delivery_supported:true,node_center_merge_supported:true};
const reviewPolicy:PublicationPolicy={mode:'review_only',delivery_mode:'center',required_checks:[]};
const prPolicy:PublicationPolicy={mode:'github',delivery_mode:'node_center_merge',required_checks:['ci']};
const initialPreview:PublicationTransitionPreview={project_version:project.version,current_policy:project.publication!,requested_policy:reviewPolicy,digest:'preview-digest',allowed:true,blockers:[],
 tasks:[{task_id:task.id,task_version:task.version,task_title:task.title,current_publisher:'center_git',requested_publisher:'review_only',issues:[]}],
 candidates:[{candidate_id:candidate.id,candidate_version:candidate.version,task_id:task.id,state:candidate.state,commit:candidate.commit,approved_commit:candidate.approved_commit,current_publisher:'center_git',requested_publisher:'review_only',issues:[]}],
 nodes:[{node_id:nodeSnapshot.node.id,node_name:nodeSnapshot.node.name,local_center:true,currently_eligible:true,requested_eligible:true,issues:[]}],center_adapter_available:false};
const approval:PublicationApprovalPreview={project_version:project.version,task_id:task.id,task_version:task.version,candidate_id:candidate.id,candidate_version:candidate.version,candidate_commit:candidate.commit,
 current_policy:project.publication!,effective_policy:reviewPolicy,publisher:'review_only',center_adapter_available:false,source_node_id:run.node_id,issues:['当前任务没有 Centre 适配器'],publication_blocked:true,requires_publication_approval:true};
const migrationPreview={candidate_id:candidate.id,task_id:task.id,candidate_version:candidate.version,task_version:task.version,project_version:project.version,commit:candidate.commit,main:candidate.main,source_run_id:run.id,node_id:run.node_id,
 policy:prPolicy,can_migrate:true,reason:'中心核对原固定材料',digest:'migration-digest',migration_version:0,state:'none',can_rollback:false};

it('Settings reviews in-flight objects before exact policy confirmation and retains old approval only as history',async()=>{
 const client=new ApiClient('owner');
 const write=vi.spyOn(client,'write').mockResolvedValueOnce(initialPreview).mockResolvedValueOnce({...project,version:6,publication:reviewPolicy});
 vi.spyOn(window,'confirm').mockReturnValue(true);
 render(<Settings section="publication" snapshot={snapshot} project={project} client={client} refresh={()=>undefined}/>);
 fireEvent.change(screen.getByLabelText('发布方式'),{target:{value:'review_only'}});
 fireEvent.click(screen.getByRole('button',{name:'预览发布策略变更'}));
 await screen.findByText(/旧批准/);
 expect(screen.getByText(/当前 Center 缺少发布适配器/)).toBeTruthy();
 expect(screen.getByRole('link',{name:'c-fixed →'}).getAttribute('href')).toBe('#candidates?id=c-fixed');
 const confirm=screen.getByRole<HTMLButtonElement>('button',{name:'确认发布策略变更'});
 expect(confirm.disabled).toBe(true);
 fireEvent.change(screen.getByLabelText('变更批准原因'),{target:{value:'保留原材料仅审查'}});
 fireEvent.click(screen.getByRole('checkbox',{name:/我已核对上述版本/}));
 fireEvent.click(confirm);
 await waitFor(()=>expect(write).toHaveBeenNthCalledWith(2,'/project/publication/confirm',{expected_version:5,policy:reviewPolicy,preview_digest:'preview-digest',reason:'保留原材料仅审查'}));
 expect(write).toHaveBeenNthCalledWith(1,'/project/publication/preview',{expected_version:5,policy:reviewPolicy});
 expect(write).toHaveBeenCalledTimes(2);
});

it('shows exact running and eligibility blockers, no confirmation after a blocked review or version change',async()=>{
 const client=new ApiClient('owner');
 const write=vi.spyOn(client,'write').mockResolvedValue({...initialPreview,allowed:false,blockers:[{kind:'run',id:run.id,reason:'尚未确认静止'}],
  nodes:[{...initialPreview.nodes![0],requested_eligible:false}]});
 const view=render(<Settings section="publication" snapshot={snapshot} project={project} client={client} refresh={()=>undefined}/>);
 fireEvent.change(screen.getByLabelText('发布方式'),{target:{value:'review_only'}});
 fireEvent.click(screen.getByRole('button',{name:'预览发布策略变更'}));
 expect(await screen.findByText(/会失去领取资格/)).toBeTruthy();
 expect(screen.getByRole('link',{name:run.id+' →'}).getAttribute('href')).toBe('#runs?id='+run.id);
 fireEvent.change(screen.getByLabelText('变更批准原因'),{target:{value:'不能自动放行'}});
 expect(screen.getByRole<HTMLButtonElement>('button',{name:'确认发布策略变更'}).disabled).toBe(true);
 view.rerender(<Settings section="publication" snapshot={{...snapshot,project:{...project,version:6}}} project={{...project,version:6}} client={client} refresh={()=>undefined}/>);
 expect(screen.getByText(/原预览不再匹配/)).toBeTruthy();
 fireEvent.click(screen.getByRole('button',{name:'确认发布策略变更'}));
 expect(write).toHaveBeenCalledTimes(1);
});

it('Task approval displays server-projected publisher and does not approve from a stale read',async()=>{
 const client=new ApiClient('owner');
 const draft={...task,state:'draft',current_candidate_id:'',approved_version:0};
 const s={...snapshot,tasks:[draft],candidates:[]};
 vi.spyOn(client,'read').mockResolvedValue({...approval,candidate_id:undefined,candidate_version:undefined,candidate_commit:undefined,derived_task:'ignored',publisher:'node_pr_center_merge'});
 const write=vi.spyOn(client,'write').mockResolvedValue(draft);
 const view=render(<Tasks snapshot={s} client={client} refresh={()=>undefined}/>);
 await screen.findByText('原主责节点自测及创建 PR，Center 最终合并（须独立授权与门禁）');
 expect(screen.getByText(/未报告可用发布适配器/)).toBeTruthy();
 expect(screen.getByRole<HTMLButtonElement>('button',{name:'批准执行'}).disabled).toBe(false);
 view.rerender(<Tasks snapshot={{...s,tasks:[{...draft,version:7}]}} client={client} refresh={()=>undefined}/>);
 expect(screen.getByRole<HTMLButtonElement>('button',{name:'批准执行'}).disabled).toBe(true);
 await screen.findByText(/发布责任与当前版本不一致/);
 expect(write).not.toHaveBeenCalled();
});

it('Candidate can request original-node PR migration with exact preview only, no old publication approval',async()=>{
 const frozen={...candidate,state:'review_only',approved_commit:''};
 const client=new ApiClient('owner');
 vi.spyOn(client,'read').mockResolvedValue(approval);
 const write=vi.spyOn(client,'write').mockResolvedValueOnce(migrationPreview).mockResolvedValueOnce({});
 vi.spyOn(window,'confirm').mockReturnValue(true);
 render(<Candidates snapshot={{...snapshot,candidates:[frozen]}} client={client} refresh={()=>undefined}/>);
 expect(await screen.findByText('仅审查，不创建或合并发布')).toBeTruthy();
 expect(screen.queryByRole('button',{name:'特别批准此 C'})).toBeNull();
 fireEvent.click(screen.getByRole('button',{name:'核对原机 PR 迁移'}));
 fireEvent.change(screen.getByLabelText('原机 PR 必需 CI 检查（每行一项）'),{target:{value:'ci'}});
 fireEvent.click(screen.getByRole('button',{name:'预览候选迁移与回退'}));
 await screen.findByRole('region',{name:'候选迁移预览'});
 fireEvent.change(screen.getByLabelText('候选迁移或回退原因'),{target:{value:'只将固定材料迁移原机'}});
 const confirm=screen.getByRole<HTMLButtonElement>('button',{name:'确认原机 PR 迁移'});
 expect(confirm.disabled).toBe(true);
 fireEvent.click(screen.getByRole('checkbox',{name:/确认已核对固定 C/}));
 fireEvent.click(confirm);
 await waitFor(()=>expect(write).toHaveBeenNthCalledWith(2,'/candidates/c-fixed/delivery-migration',{expected_digest:'migration-digest',policy:prPolicy,reason:'只将固定材料迁移原机',action:'migrate'}));
 expect(write).toHaveBeenNthCalledWith(1,'/candidates/c-fixed/delivery-migration/preview',{policy:prPolicy});
 expect(write).toHaveBeenCalledTimes(2);
 expect(screen.queryByRole('button',{name:'特别批准此 C'})).toBeNull();
});

it('shows existing migration receipt, allows only checked rollback preserving the prior policy, never old approval',async()=>{
 const receipt:CandidateDeliveryMigrationReceipt={candidate_id:candidate.id,task_id:task.id,commit:candidate.commit,main:candidate.main,source_run_id:run.id,node_id:run.node_id,migration_version:1,state:'active',
 policy:prPolicy,original_policy:reviewPolicy,materialized_digest:'material',requires_publication_approval:true};
 const moved={...candidate,delivery_migration:receipt,approved_commit:''};
 const client=new ApiClient('owner');
 vi.spyOn(client,'read').mockResolvedValue({...approval,publisher:'node_pr_center_merge',effective_policy:prPolicy});
 const write=vi.spyOn(client,'write').mockResolvedValueOnce({...migrationPreview,state:'active',migration_version:1,can_migrate:false,can_rollback:true,reason:'尚无远端绑定',digest:'rollback-digest'}).mockResolvedValueOnce({...receipt,state:'rolled_back'});
 vi.spyOn(window,'confirm').mockReturnValue(true);
 render(<Candidates snapshot={{...snapshot,candidates:[moved]}} client={client} refresh={()=>undefined}/>);
 expect(screen.getByText(/当前版本不提供迁移后的最终合并授权/)).toBeTruthy();
 expect(screen.queryByRole('button',{name:'特别批准此 C'})).toBeNull();
 fireEvent.click(screen.getByRole('button',{name:'预览候选迁移与回退'}));
 expect(await screen.findByText(/原 Run/)).toBeTruthy();
 expect(screen.queryByRole('button',{name:'确认原机 PR 迁移'})).toBeNull();
 fireEvent.change(screen.getByLabelText('候选迁移或回退原因'),{target:{value:'停止迁移'}});
 fireEvent.click(screen.getByRole('checkbox',{name:/确认已核对固定 C/}));
 fireEvent.click(screen.getByRole('button',{name:'确认回退迁移（保留只审查）'}));
 await waitFor(()=>expect(write).toHaveBeenNthCalledWith(2,'/candidates/c-fixed/delivery-migration',{expected_digest:'rollback-digest',policy:prPolicy,reason:'停止迁移',action:'rollback'}));
 expect(write).toHaveBeenCalledTimes(2);
});

it('invalidates a candidate approval preview when its original node loses eligibility before confirming migration',async()=>{
 const frozen={...candidate,state:'review_only',approved_commit:''};
 const client=new ApiClient('owner');
 vi.spyOn(client,'read').mockResolvedValue(approval);
 const write=vi.spyOn(client,'write').mockResolvedValue(migrationPreview);
 const s={...snapshot,candidates:[frozen]};
 const view=render(<Candidates snapshot={s} client={client} refresh={()=>undefined}/>);
 fireEvent.click(screen.getByRole('button',{name:'核对原机 PR 迁移'}));
 fireEvent.change(screen.getByLabelText('原机 PR 必需 CI 检查（每行一项）'),{target:{value:'ci'}});
 fireEvent.click(screen.getByRole('button',{name:'预览候选迁移与回退'}));
 await screen.findByRole('region',{name:'候选迁移预览'});
 fireEvent.change(screen.getByLabelText('候选迁移或回退原因'),{target:{value:'原机迁移'}});
 fireEvent.click(screen.getByRole('checkbox',{name:/确认已核对固定 C/}));
 const confirm=screen.getByRole<HTMLButtonElement>('button',{name:'确认原机 PR 迁移'});
 expect(confirm.disabled).toBe(false);
 view.rerender(<Candidates snapshot={{...s,nodes:s.nodes!.map(n=>({...n,revoked:true}))}} client={client} refresh={()=>undefined}/>);
 expect(screen.getByText(/预览版本或输入变化/)).toBeTruthy();
 expect(confirm.disabled).toBe(true);
 fireEvent.click(confirm);
 expect(write).toHaveBeenCalledTimes(1);
});
