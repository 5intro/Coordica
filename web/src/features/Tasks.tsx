import { DispatchTaskStatus, dispatchTaskHeadline } from './DispatchDiagnostics';
import { deliveryHold, deliveryLabel, TaskArtifactType, TaskDeliveryOutcome } from './DeliveryOutcome';
import { FixedCandidateHandoff } from './FixedCandidateHandoff';
import { IntegrationHoldStatus } from './IntegrationHoldStatus';
import { integrationHoldSummary, taskHeldCandidate, unknownPublication } from './integrationHoldModel';
import { RepositoryNetworkStatus } from './NetworkSettings';
import { useId, useLayoutEffect, useRef, useState } from 'react';
import type { Snapshot, Task } from '../api.generated';
import { ApiClient } from '../api/client';
import { WorkspaceRecords } from '../components/WorkspaceRecords';
import { Glass } from '../components/material/Glass';
import { Budget, Empty, Feedback, SectionTitle, Status, duration, time } from '../components/ui';
import { useAction } from '../hooks/useAction';
import { TaskScopeEditor } from './TaskScopeEditor';
import type { ScopePreviewSnapshot } from './ScopePreview';
import { TaskRouting } from './TaskRouting';
import { TaskForm } from './TaskForm';
import { WorkShares, TaskWorkShare, dispatchWaitLabel, workShareSupported, nodeIdentity, type SharedTask, type ShareSnapshot } from './WorkShares';
import {PublicationResponsibility,usePublicationApprovalPreview} from './PublicationResponsibility';
import { TaskAllowedPaths, TaskApprovalEvidence } from './TaskApprovalEvidence';
import { LeaderTaskApprovalEvidence } from './LeaderTaskApprovalEvidence';
import { LeaderDraftAssessment } from './LeaderDraftAssessment';
import { usePoolSearch } from '../hooks/usePoolSearch';
import { routeName, routeParams, useRouteField } from '../hooks/useRouteField';
import { matches, decisionRecords } from './management';
import { repairDecisionFor, repairReasonLabel, repairResumeAvailable, repairResumeRequest } from './repairDecisionModel';
import { ScopeRequests } from './ScopeRequests';
import { WorkHistory } from './WorkHistory';
import { TaskRunHistory } from './TaskRunHistory';
import { executionFailureHint, failedTaskLaunch, taskDisplayState, terminalTask } from './taskState';
import { stateLabel, roleLabel, reasonLabel } from '../components/ui';
import { BudgetEditor, PreparationRecovery } from './Recovery';
import { DSHResume, latestDSHResumeRun } from './DSHResume';

type TaskViewProps = { snapshot: Snapshot; client: ApiClient; refresh: () => void; snapshotStale?: boolean };

export function Tasks({ snapshot, client, refresh, initialId, snapshotStale = false }: TaskViewProps & { initialId?: string }) {
  const tasks = (snapshot.tasks ?? []) as SharedTask[];
  const sharesAvailable = workShareSupported(snapshot as Snapshot & ShareSnapshot);
  const statusFor = (task: Task) => {
    const evidence = !snapshotStale && task.state === 'ready' ? snapshot.dispatch_diagnostics?.tasks?.[task.id] : undefined;
    return evidence?.length && !evidence.some(a=>a.code==='eligible') ? 'blocked' : taskDisplayState(task, snapshot.runs ?? []);
  };
  const [selected, setSelected] = useRouteField('tasks', 'id', initialId ?? tasks[0]?.id ?? '');
  const [filter, setFilter] = useRouteField('tasks', 'filter', 'all');
  const search = usePoolSearch('tasks');
  const [toolFilter, setToolFilter] = useRouteField('tasks', 'toolFilter', 'all');
  const [holdFilter, setHoldFilter] = useRouteField('tasks', 'holdFilter', 'all');
  const [sort, setSort] = useRouteField('tasks', 'sort', 'newest');
  const shown = tasks.filter((task) => (filter === 'all' || (filter === 'active' ? !terminalTask(task.state) : filter === 'history' ? terminalTask(task.state) : statusFor(task) === filter)) && (toolFilter === 'all' || task.tool === toolFilter) && (holdFilter === 'all' || Boolean(task.hold_reason) === (holdFilter === 'held')) && matches(search.value, [task.id, task.title, task.description, task.tool, statusFor(task), task.hold_reason, dispatchWaitLabel(task.dispatch_wait_reason), (snapshot as Snapshot & ShareSnapshot).work_shares?.find((share) => share.id === task.work_share_id)?.title, task.assigned_node_id ? nodeIdentity(task.assigned_node_id, snapshot.nodes ?? []) : undefined, ...(task.dependencies ?? []).flatMap((id) => [id, tasks.find((t) => t.id === id)?.title]), ...(snapshot.runs ?? []).filter((r) => r.id === task.current_run_id).flatMap((r) => [r.kind, r.node_id, (snapshot.nodes ?? []).find((n) => n.id === r.node_id)?.name, r.detail])])).sort((a, b) => sort === 'title' ? a.title.localeCompare(b.title, 'zh-CN') : (sort === 'oldest' ? 1 : -1) * a.created_at.localeCompare(b.created_at));
  const task = tasks.find((item) => item.id === selected);
  const listRef = useRef<HTMLElement>(null);
  const selectedRow = useRef<HTMLTableRowElement>(null);
  const handledTask = useRef<string | null>(null);
  const linkedTask = routeName() === 'tasks' ? routeParams().get('id') : null;

  useLayoutEffect(() => {
    if (!linkedTask || linkedTask !== selected || handledTask.current === linkedTask) return;
    // This pool stays mounted across pages. A return to the same task keeps
    // the user's scroll position, including when a filter hides that row.
    handledTask.current = linkedTask;
    const list = listRef.current;
    const row = selectedRow.current;
    if (!list || !row) return;
    const top = list.getBoundingClientRect().top + list.clientTop;
    const bounds = row.getBoundingClientRect();
    const bottom = top + list.clientHeight;
    if (bounds.top < top) list.scrollTop += Math.floor(bounds.top - top);
    else if (bounds.bottom > bottom) list.scrollTop += Math.ceil(bounds.bottom - bottom);
  }, [linkedTask, selected]);
  return <>{snapshot.repository_network_issue && <RepositoryNetworkStatus issue={snapshot.repository_network_issue} client={client} refresh={refresh}/>}<SectionTitle title="任务池" actions={<>{sharesAvailable && <button onClick={() => setSelected('shares')}>工作份额</button>}<button className="primary" onClick={() => setSelected('new')}>新建任务 ＋</button></>} filters={<div className="segmented" aria-label="列表范围"><button aria-pressed={filter === 'all'} onClick={() => setFilter('all')}>全部</button><button aria-pressed={filter === 'active'} onClick={() => setFilter('active')}>活动</button><button aria-pressed={filter === 'history'} onClick={() => setFilter('history')}>历史</button></div>} />
    <WorkspaceRecords title={selected === 'shares' ? '项目工作份额' : selected === 'new' ? '新任务' : task?.title || '任务详情'} outsideResults={task && !shown.includes(task) ? task.id : undefined} browser={<>
        <div className="task-toolbar">
          <label className="search"><span className="sr-only">搜索任务</span><input type="search" placeholder="标题、工具、节点、阻断或 ID" {...search} /></label>
          <details className="filter-options">
            <summary>筛选与排序</summary>
            <div className="actions">
              <label><span className="sr-only">任务筛选</span>
                <select value={filter} onChange={(e) => setFilter(e.target.value)}>
                  <option value="all">全部状态 · {tasks.length}</option>
                  <option value="active">待推进</option>
                  <option value="history">历史 · 已完成 / 已取消</option>
                  {[...new Set(tasks.map(statusFor))].filter((state) => !['draft', 'integrated', 'verified', 'cancelled'].includes(state)).map((state) => <option key={state} value={state}>{stateLabel(state)}</option>)}
                  <option value="draft">待批准</option>
                  <option value="integrated">已集成</option>
                  <option value="verified">验证完成</option>
                  <option value="cancelled">已取消</option>
                </select>
              </label>
              <select aria-label="任务工具" value={toolFilter} onChange={(e) => setToolFilter(e.target.value)}><option value="all">全部工具</option>{[...new Set(tasks.map((t) => t.tool))].map((tool) => <option key={tool}>{tool}</option>)}</select>
              <select aria-label="任务阻断" value={holdFilter} onChange={(e) => setHoldFilter(e.target.value)}><option value="all">全部阻断</option><option value="held">有阻断</option><option value="clear">无阻断</option></select>
              <select aria-label="任务排序" value={sort} onChange={(e) => setSort(e.target.value)}><option value="newest">最新优先</option><option value="oldest">最早优先</option><option value="title">标题</option></select>
            </div>
          </details>
          <span className="count">{shown.length} / {tasks.length} 项</span>
        </div>
        <section className="panel table-scroll collection-list" aria-label="任务列表" ref={listRef}>
          {shown.length ? <table className="collection-table">
            <thead className="sr-only"><tr><th>任务</th></tr></thead>
            <tbody>{shown.map((item) => {
              const run = (snapshot.runs ?? []).find((r) => r.id === item.current_run_id);
              const isSelected = item.id === selected;
              const integrationWait = integrationHoldSummary(taskHeldCandidate(snapshot,item));
              return <tr key={item.id} ref={isSelected ? selectedRow : undefined}><td>
                <Glass className={`work-card ${isSelected ? 'selected-record' : ''}`} radius={14}>
                  <div className="collection-item">
                    <div className="task-row-heading">
                      <button className="text-button" aria-pressed={isSelected} onClick={() => setSelected(item.id)}>{item.title}</button>
                      <Status value={statusFor(item)} label={!snapshotStale && item.state === "ready" ? dispatchTaskHeadline(snapshot.dispatch_diagnostics?.tasks?.[item.id]) : undefined}/>
                    </div>
                    {deliveryLabel(item) && <small className="collection-hold">{deliveryLabel(item)}</small>}
                    {integrationWait && <small className="collection-hold">{integrationWait}</small>}
                    {item.dispatch_wait_reason && <small className="collection-hold">{dispatchWaitLabel(item.dispatch_wait_reason)}</small>}
                    {item.hold_reason && <small className="collection-hold">阻断原因：{reasonLabel(item.hold_reason)}</small>}
                    <span className="collection-item-meta">
                      <small>{item.tool}</small>
                      {run && <a href={`#runs?id=${encodeURIComponent(run.id)}`}>
                        {roleLabel(run.kind)} · {(snapshot.nodes ?? []).find((n) => n.id === run.node_id)?.name ?? '主机未命名'}
                      </a>}
                      {!run && item.current_run_id && <a href={`#runs?id=${encodeURIComponent(item.current_run_id)}`}>核对当前运行 →</a>}
                      {!run && !item.current_run_id && item.current_candidate_id &&
                        <a href={`#candidates?id=${encodeURIComponent(item.current_candidate_id)}`}>查看当前候选 →</a>}
                      {!!item.dependencies?.length &&
                        <button className="text-button" onClick={() => setSelected(item.id)}>{item.dependencies.length} 项前置 →</button>}
                    </span>
                  </div>
                </Glass>
              </td></tr>;
            })}</tbody>
          </table> : <Empty title={tasks.length ? '没有匹配任务' : '任务池为空'}>调整筛选，或建立一个新任务。</Empty>}
        </section>
      </>}>
        <div>{selected === 'shares' ? <WorkShares snapshot={snapshot} client={client} refresh={refresh} snapshotStale={snapshotStale} /> : selected === 'new' ? <TaskForm snapshot={snapshot} client={client} refresh={refresh}
          requirements={snapshot.requirements ?? []} tasks={tasks} nodes={snapshot.nodes ?? []}
          onCreated={setSelected} onCancel={() => setSelected(tasks[0]?.id ?? '')} /> :
          task ? <TaskDetail onSelect={setSelected} key={task.id} task={task}
            snapshot={snapshot} snapshotStale={snapshotStale} client={client} refresh={refresh} /> :
            <div className="panel"><Empty title={selected ? '任务不存在于当前快照' : '选择一项任务'}>查看契约、预算与交付依据。</Empty></div>}
        </div>
    </WorkspaceRecords>
  </>;
}

function TaskDetail({ task, snapshot, snapshotStale, client, refresh, onSelect }: TaskViewProps & { task: SharedTask; onSelect: (id: string) => void }) {
  const action = useAction(refresh);
  const approvalScopeId = useId();
  const [scopeDraft, setScopeDraft] = useState<{ version: number; paths: string[] }>();
  const [budgetDraft, setBudgetDraft] = useState<Task>();
  const [submittedRepair, setSubmittedRepair] = useState('');
  const runs = (snapshot.runs ?? []).filter((run) => run.task_id === task.id);
  const candidate = snapshot.candidates?.find((item) => item.id === task.current_candidate_id && item.task_id === task.id);
  const publicationWait = taskHeldCandidate(snapshot,task);
  const remoteUnknown = unknownPublication(publicationWait);
  const currentRun = runs.find((run) => run.id === task.current_run_id);
  const sourceRun = runs.find((run) => run.id === candidate?.source_run_id);
  const repairDecision = repairDecisionFor(snapshot, task);
  const rejectedRepair = Boolean(repairDecision && candidate?.state === 'rejected');
  const repairSignature = repairDecision ? JSON.stringify([task.version, repairDecision.candidate_version, task.authorization_version]) : '';
  const repairMayResume = repairDecision && repairResumeAvailable(snapshot, task, repairDecision, snapshotStale) && submittedRepair !== repairSignature;
  const repairEntry = repairDecision?.inbox ? decisionRecords(snapshot).find(row => row.task?.id === task.id && row.repairDecision) : undefined;
  const linkedRun = currentRun ?? sourceRun;
  const failure = failedTaskLaunch(task, runs);
  const dshRun = latestDSHResumeRun(task, runs);
  const dshNode = snapshot.nodes?.find((node) => node.id === dshRun?.node_id);
  const workbenchResume = Boolean(dshNode && !dshNode.revoked && !dshNode.draining && !dshNode.disabled_new_work &&
    (!dshNode.scheduling_configured || dshNode.tools?.some((tool) => tool.tool === 'dsh' && tool.enabled && tool.implement)) &&
    dshNode.capabilities?.some((cap) => cap.tool === 'dsh' && cap.available && cap.dsh_workbench_resume));
  const resumeLabel = rejectedRepair ? '恢复原机返修' : dshRun ? '恢复执行（新 Run）' : '恢复';
  const terminal = terminalTask(task.state);
  const blocked = Boolean(task.hold_reason);
  const explainPausedResources = !snapshotStale && !terminal && task.hold_reason === 'paused'
    && Boolean(task.hot_resources?.length) && runs.some((run) => run.kind === 'implement');
  const pendingApproval = task.state === 'draft';
  const publicationPreview=usePublicationApprovalPreview(client,snapshot,task,undefined,pendingApproval,Boolean(snapshotStale));
  const scopeIssue = pendingApproval ? snapshot.task_scope_issues?.[task.id] : undefined;
  const explainApprovalScope = pendingApproval && task.tool === 'codex';
  const goal = snapshot.planning_document;
  const approvedAfterGoalChange = task.hold_reason === 'goal_changed' && task.state === 'ready' &&
    task.approved_version > 0 && goal?.status === 'admitted' &&
    task.goal_version === goal.version && task.goal_authorization_version === goal.authorization_version;
  const usedPilotClaim = Boolean(task.codex_pilot_node_id && task.generation > 0 && !task.current_candidate_id);
  const pilotNode = snapshot.nodes?.find((node) => node.id === task.codex_pilot_node_id);
  async function transition(command: string, message: string) {
    if(command==='approve'&&!publicationPreview.ready)return;
    // A pending remote result is not a failed execution to be replayed.
    if (command === 'resume' && (remoteUnknown || deliveryHold(task))) return;
    if (command === 'resume' && rejectedRepair && repairDecision) {
      if (!repairMayResume || !window.confirm('仅恢复当前固定候选在原主机的下一轮返修？此次使用一次已获授权的修复额度，不扩大权限，后续仍须重新验证和审查。')) return;
      if (await action.execute(() => client.write<Task>(`/tasks/${encodeURIComponent(task.id)}/resume`, repairResumeRequest(task, repairDecision)),
        '已请求原机返修，等待原主机领取。')) setSubmittedRepair(repairSignature);
      return;
    }
    void action.execute(() => client.write<Task>(`/tasks/${encodeURIComponent(task.id)}/${command}`, { expected_version: task.version }), message);
  }
  return <article className="panel task-detail"><div className="record-meta"><Status value={!snapshotStale && task.state === "ready" && snapshot.dispatch_diagnostics?.tasks?.[task.id]?.length && !snapshot.dispatch_diagnostics.tasks[task.id]!.some(a=>a.code==="eligible") ? "blocked" : taskDisplayState(task, runs)} label={!snapshotStale && task.state === "ready" ? dispatchTaskHeadline(snapshot.dispatch_diagnostics?.tasks?.[task.id]) : undefined}/></div>{!pendingApproval && task.codex_pilot_node_id && <p>Codex 内测执行主机 {pilotNode?.name ?? task.codex_pilot_node_id}</p>}<details><summary>技术详情</summary><p>任务：<code>{task.id}</code> · v{task.version}</p><p>候选：<code>{task.current_candidate_id || '无'}</code></p><p>运行：<code>{task.current_run_id || '无'}</code></p><p>任务原始状态：<code>{task.state}</code></p><p>阻断原因原始值：<code>{task.hold_reason || '无'}</code></p></details><h2>{task.title}</h2><a className="pool-detail-link" href={`#tasks?id=${encodeURIComponent(task.id)}`}>任务永久链接</a><details><summary>技术详情：授权版本</summary><div className="contract-meta"><span>契约 v{task.version}</span><span>授权 v{task.authorization_version}</span><span>分配代次 {task.generation}</span></div></details>
    <DispatchTaskStatus assessments={snapshot.dispatch_diagnostics?.tasks?.[task.id]} stale={snapshotStale} raw={task.state} names={Object.fromEntries((snapshot.nodes ?? []).map(n=>[n.id,n.name]))} owner/>
    <FixedCandidateHandoff task={task} snapshot={snapshot} client={client} refresh={refresh} stale={snapshotStale || remoteUnknown}/>
    <TaskRouting key={`roles:${task.version}`} task={task} snapshot={snapshot} stale={snapshotStale || remoteUnknown} client={client} refresh={refresh} />
    <TaskWorkShare key={task.version} task={task} snapshot={snapshot} snapshotStale={snapshotStale || remoteUnknown} client={client} refresh={refresh} />
    {(linkedRun || candidate) && <nav className="task-record-links" aria-label="任务记录">
      {linkedRun && <a href={`#runs?id=${encodeURIComponent(linkedRun.id)}`}>
        {currentRun ? '查看当前 Run' : '查看候选来源 Run'}
      </a>}
      {candidate && <a href={`#candidates?id=${encodeURIComponent(candidate.id)}`}>查看当前候选</a>}
    </nav>}
    {publicationWait && <IntegrationHoldStatus candidate={publicationWait} snapshot={snapshot} refresh={refresh} surface="task" stale={snapshotStale}/> }
    <TaskArtifactType task={task}/>
    <TaskDeliveryOutcome key={`${task.id}:${task.version}`} task={task} snapshot={snapshot} client={client} refresh={refresh} stale={snapshotStale} remoteUnknown={remoteUnknown}/>
    {task.hold_reason && <p className="hold">
      阻断原因：{repairDecision ? repairReasonLabel(repairDecision.reason) : reasonLabel(task.hold_reason)}
      {repairDecision && <>。{repairDecision.message} {repairEntry && <a href={`#blocks?id=${encodeURIComponent(repairEntry.id)}`}>查看原机返修决策 →</a>}</>}
      {task.hold_reason === 'execution_preflight_failed' && <>。请在 Agent 管理核对主责节点实际预检；修复并重新上报后，已开启自动化且无任何历史执行的已批准定向任务可自动接单；其他情况由 Owner 点击「恢复」。中心重新校验，不换机或降低隔离。</>}
      {failure && <>。{executionFailureHint(failure)} <a href={`#runs?id=${encodeURIComponent(failure.id)}`}>查看原执行</a></>}
      {approvedAfterGoalChange && `。任务已批准，请点击「${resumeLabel}」后再等待领取。`}
    </p>}
    {explainPausedResources && <p className="muted">进程确认静止后，暂停任务仍保留已取得的排他资源。</p>}
    <div className="task-authorization-status">
      <p>任务契约：{pendingApproval || !task.approved_version ? '未批准' : '已批准'}</p>
      <p>当前派发：{snapshotStale ? '中心状态待核对' : snapshot.project?.paused ? '项目调度暂停（不能领取）' : pendingApproval ? '等待契约批准' : '项目未暂停，仍需满足执行前置条件'}</p>
    </div>
    <LeaderTaskApprovalEvidence task={task} settings={snapshot.automation} stale={Boolean(snapshotStale)} />
    <LeaderDraftAssessment key={`${snapshot.project?.id}:${task.id}:${task.version}:${task.authorization_version}:${snapshot.planning_document?.version}:${snapshot.planning_document?.authorization_version}`} task={task} snapshot={snapshot} client={client} refresh={refresh} stale={snapshotStale} />
    {pendingApproval && <TaskApprovalEvidence task={task} runner={pilotNode} nodes={snapshot.nodes ?? []} snapshotStale={Boolean(snapshotStale)} scopeIssue={scopeIssue} />}
    {explainApprovalScope && <p id={approvalScopeId} className="muted">此处仅授权 Runner 启动任务。工作台无法处理 Codex 命令审批。</p>}
    {pendingApproval&&<PublicationResponsibility state={publicationPreview} snapshot={snapshot}/>}
    <div className="actions task-actions">
      {pendingApproval && <button className="primary" disabled={action.busy || !publicationPreview.ready || Boolean(scopeIssue && !snapshotStale)}
        aria-describedby={explainApprovalScope ? approvalScopeId : undefined}
        onClick={() => transition('approve', '任务契约已批准。')}>批准执行</button>}
      {!terminal && (blocked
        ? <button className="secondary" disabled={action.busy || usedPilotClaim || remoteUnknown || deliveryHold(task) || (rejectedRepair && !repairMayResume)}
          onClick={() => transition('resume', '已请求恢复任务。')}>{resumeLabel}</button>
        : <button className="secondary" disabled={action.busy}
          onClick={() => transition('pause', '已请求暂停任务。')}>暂停</button>)}
      {!terminal && <button className="secondary" disabled={action.busy || Boolean(task.current_run_id)}
        onClick={() => setBudgetDraft(budgetDraft ? undefined : { ...task })}>调整预算</button>}
      {!terminal && <button className="secondary" disabled={action.busy}
        onClick={() => setScopeDraft(scopeDraft ? undefined : { version: task.version, paths: task.allowed_paths ?? [] })}>调整范围</button>}
      {!terminal && <button className="text-button danger" disabled={action.busy} onClick={() => {
        if (window.confirm(`撤销“${task.title}”的继续执行授权？已发生的集成不会自动撤回。`)) transition('cancel', '任务已取消。');
      }}>取消任务</button>}
    </div>
    <Feedback {...action} notice={failure ? undefined : action.notice} />
    {dshRun && <DSHResume key={`${dshRun.id}:${dshRun.version}:${task.version}`} task={task} run={dshRun}
      client={client} nodeName={dshNode?.name} workbenchResume={workbenchResume} sendFollowup={workbenchResume && dshNode?.capabilities?.some((cap) => cap.tool === 'dsh' && cap.available && cap.dsh_followup_execution)} prepareFollowup={workbenchResume && dshNode?.capabilities?.some((cap) => cap.tool === 'dsh' && cap.available && cap.dsh_workbench_resume && cap.dsh_followup_preparation)} />}
    {!terminal && budgetDraft && <BudgetEditor task={budgetDraft} client={client} refresh={refresh} onClose={() => setBudgetDraft(undefined)} />}{!terminal && scopeDraft && <TaskScopeEditor task={task} version={scopeDraft.version} initialPaths={scopeDraft.paths} supported={(snapshot as Snapshot & ScopePreviewSnapshot).scope_preview_supported} stale={snapshotStale} client={client} refresh={refresh} close={() => setScopeDraft(undefined)} />}<WorkHistory client={client} anchor={{ kind: 'task', id: task.id }} />
    {!pendingApproval && <>
      <section className="detail-section"><h3>目标与非目标</h3><p className="preserve-lines">{task.description}</p></section>
      <section className="detail-section"><h3>验收</h3><p className="preserve-lines">{task.acceptance}</p></section>
    </>}
    <section className="detail-section"><h3>累计用时</h3><Budget used={task.used_seconds} reserved={task.reserved_seconds} total={snapshot.automation.enforce_time_limits ? task.budget_seconds : 0} /><dl className="facts"><dt>单 Run 上限</dt><dd>{snapshot.automation.enforce_time_limits && task.max_run_seconds > 0 ? duration(task.max_run_seconds) : '进度监管 · 无固定限时'}</dd><dt>修复 / 重试</dt><dd>{task.repairs} / {task.max_repairs} 轮 · {task.retries} / {task.max_retries} 次</dd></dl></section><section className="detail-section"><h3>{pendingApproval ? '需求与依赖' : '授权范围'}</h3>{!pendingApproval && <TaskAllowedPaths paths={task.allowed_paths} />}{(task.hot_resources ?? []).length > 0 && <p className="muted">热点：{(task.hot_resources ?? []).join('、')}</p>}<div>前置：{task.dependencies?.length ? task.dependencies.map((id) => <a className="work-link" key={id} href={`#tasks?id=${encodeURIComponent(id)}`} onClick={(event) => { event.preventDefault(); onSelect(id); }}>{snapshot.tasks?.find((t) => t.id === id)?.title ?? '未命名任务'} →</a>) : '无前置任务'}</div><p className="muted">创建于 {time(task.created_at)}</p><div>需求：{(task.requirement_ids ?? []).map((id) => <a className="data-row" key={id} href={`#requirements?id=${encodeURIComponent(id)}`}>{(snapshot.requirements ?? []).find((r) => r.id === id)?.title ?? '关联需求'} →</a>)}{!task.requirement_ids?.length && '未关联'}</div></section>{snapshot.scope_requests?.some((request) => request.task_id === task.id) && <ScopeRequests snapshot={snapshot} taskId={task.id} client={client} refresh={refresh} stale={snapshotStale} />}<PreparationRecovery task={task} snapshot={snapshot} client={client} refresh={refresh} />{task.test_run_id && <p>失败测试修复：<a href={`#testing?run=${encodeURIComponent(task.test_run_id)}`}>查看关联失败报告</a></p>}
    <TaskRunHistory task={task} runs={runs} snapshot={snapshot} approvedAfterGoalChange={approvedAfterGoalChange} /></article>;
}
