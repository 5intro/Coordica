import type { NodeSnapshot } from '../api.generated';
import { WorkspaceOverviewPools, type OverviewPool } from '../components/WorkspaceOverview';
import { Glass } from '../components/material/Glass';
import { reasonLabel, stateLabel } from '../components/ui';
import type { RunnerPage } from './workspacePages';
import { runnerAllows } from '../api/workspaceAccess';
import { runnerHumanDecision, taskWait } from './runnerState';

/** Same four pool presentation as Center. Counts and preview entries are taken
 * only from this node's authenticated snapshot, never from the Owner API. */
export function RunnerOverviewPools({ snapshot, stale, navigate }: {
  snapshot: NodeSnapshot; stale: boolean; navigate: (page: RunnerPage,id?: string)=>void;
}) {
  type Preview = {id:string; title:string; detail:string};
  const requirementsAllowed = runnerAllows(snapshot,'read_own_requirements');
  const claimedRequirementsAvailable = requirementsAllowed && snapshot.claimed_pools_scoped===true;
  const assignedAllowed = runnerAllows(snapshot,'read_assigned_tasks');
  const runsAllowed = runnerAllows(snapshot,'read_own_runs');
  const tasksAllowed = assignedAllowed || runsAllowed;
  const reviewsAllowed = runnerAllows(snapshot,'read_own_receipts');
  const ownRunTasks = new Set((snapshot.runs??[]).filter(run=>run.node_id===snapshot.node.id).map(run=>run.task_id));
  const tasks = tasksAllowed ? (snapshot.tasks ?? []).filter(task=>ownRunTasks.has(task.id) && (snapshot.assigned_task_ids?.includes(task.id)?assignedAllowed:runsAllowed)) : [];
  const requirements = claimedRequirementsAvailable ? (snapshot.workbench?.claimed_requirements ?? []).filter(req=>ownRunTasks.has(req.task_id)) : [];
  const reviews = reviewsAllowed ? snapshot.workbench?.reviews ?? [] : [];
  const blocks = tasks.filter(runnerHumanDecision);
  const titles = new Map(tasks.map(task=>[task.id,task.title]));
  const summarize = <T,>(records:T[], label:string, detail:(value:T)=>string): Preview[] =>
    records.length ? [{id:'summary',title:label,detail:detail(records[0])}] : [];
  const pools: OverviewPool<RunnerPage,Preview>[] = [
    {page:'requirements',icon:'idea',title:'需求池',entries:summarize(requirements,'实际领取关联需求',()=>`共 ${requirements.length} 项`),
      count:claimedRequirementsAvailable?requirements.length:'—',empty:!requirementsAllowed?'未授权读取需求记录':claimedRequirementsAvailable?'尚无已领取任务的需求回执':'当前中心未提供领取关联需求',hint:requirementsAllowed?'提交给 Leader 的回执请在 Leader 页查看。':'当前节点不能查看。'},
    {page:'tasks',icon:'task',title:'任务池',entries:summarize(tasks,'本机任务记录',()=>`共 ${tasks.length} 项`),
      count:tasksAllowed?tasks.length:'—',empty:tasksAllowed?'尚无本机任务':'未授权读取任务记录',hint:tasksAllowed?'只显示本机实际领取任务与执行记录。':'当前节点不能查看。'},
    {page:'candidates',icon:'review',title:'审查池',entries:summarize(reviews,'本机审查回执',r=>stateLabel(r.state)+' · '+(titles.get(r.task_id) ? '关联任务已核对' : '原任务不可见')),
      count:reviewsAllowed?reviews.length:'—',empty:!reviewsAllowed?'未授权读取审查回执':snapshot.workbench?'尚无本机候选':'当前中心未提供审查回执',hint:'不代表独立评审或门禁通过。'},
    {page:'blocks',icon:'block',title:'阻断池',entries:summarize(blocks,'本机任务阻断',t=>taskWait(t) || reasonLabel(t.hold_reason)),
      count:tasksAllowed?blocks.length:'—',empty:tasksAllowed?'暂无本机任务阻断':'未授权读取任务阻断',hint:'仅显示需要人决定的本机任务；等待和异常在源页面。'},
  ].map(pool=>({...pool,countLabel:`${pool.title}本机可见记录数`})) as OverviewPool<RunnerPage,Preview>[];
  return <WorkspaceOverviewPools pools={pools} stale={stale} open={(page,title)=><a href={`#${page}`}
    onClick={event=>{event.preventDefault();navigate(page);}}>{title}</a>} row={entry=><li key={entry.id}><Glass className="work-card" radius={14}>
      <div className="overview-row"><strong>{entry.title}</strong><span className="overview-row-meta"><small>{entry.detail}</small></span></div>
    </Glass></li>} storageKey="coordica.runner.pool-height"/>;
}
