import { useEffect, useMemo, useRef, useState } from 'react';
import type { NodeSnapshot, Requirement } from '../api.generated';
import { LocalClient } from '../api/localClient';
import { ApiClient } from '../api/client';
import { UpdateControl, type UpdateObservation } from '../components/UpdateControl';
import { localConsoleURL } from '../api/connection';
import { Empty, Feedback, time } from '../components/ui';
import { useSnapshot } from '../hooks/useSnapshot';
import { RunnerRequirementReceipt } from './RunnerRequirementReceipt';
import { RunnerSubmissions } from './RunnerSubmissions';
import { WorkspaceWorkbench, WorkspacePageSurface } from '../components/WorkspaceWorkbench';
import { runnerRoutes, workspacePageName, type RunnerPage } from './workspacePages';
import { useWorkspaceRoute } from '../hooks/useWorkspaceRoute';
import { Icon } from '../components/material/icons';
import { RunnerActivity } from './RunnerActivity';
import { RunnerOverviewPools } from './RunnerOverviewPools';
import { DispatchHostStatus } from './DispatchDiagnostics';
import { RunnerIdentity, RunnerTools } from './RunnerTools';
import { RunnerPools } from './RunnerPools';
import { RunnerOwnTests } from './testing/RunnerOwnTests';
import { runnerAllows } from '../api/workspaceAccess';
import { accessDenied, discardRunnerSnapshot } from './runnerState';
import './overview.css';
import './runner.css';

export function RunnerWorkspace({ client: providedClient, centerConsoleURL, updateSupported }: { client?: LocalClient; centerConsoleURL?: string; updateSupported?: boolean }) {
  const client = useMemo(() => providedClient ?? new LocalClient(), [providedClient]);
  const state = useSnapshot(client, 3000, discardRunnerSnapshot);
  const lastNode = useRef<string | undefined>(undefined);
  const changedIdentity = Boolean(state.snapshot?.node.id && lastNode.current && lastNode.current !== state.snapshot.node.id);
  useEffect(() => {
    const next = state.snapshot?.node.id;
    if (next && lastNode.current && lastNode.current !== next) {
      window.history.replaceState({}, '', '#overview');
      window.dispatchEvent(new Event('coordica-route'));
    }
    if (next) lastNode.current = next;
  }, [state.snapshot?.node.id]);
  return <RunnerView key={state.snapshot?.node.id} client={client} centerConsoleURL={centerConsoleURL} updateSupported={updateSupported} resetRoute={changedIdentity} {...state} />;
}

type ViewProps = ReturnType<typeof useSnapshot<NodeSnapshot>> & { client: LocalClient; centerConsoleURL?: string; updateSupported?: boolean; resetRoute: boolean };
function RunnerView({ client, centerConsoleURL, snapshot, error, cause, updatedAt, loading, refresh, updateSupported, resetRoute }: ViewProps) {
  const updateClient = useMemo(() => new ApiClient(''), []);
  const {page,focusId:focus,navigate:changePage} = useWorkspaceRoute(runnerRoutes,'overview',resetRoute);
  const [related, setRelated] = useState(() => page === 'leader' ? focus ?? '' : '');
  useEffect(() => { if (page === 'leader' && focus) setRelated(focus); }, [page, focus]);
  const denied = accessDenied(cause);
  const incompatible = !denied && discardRunnerSnapshot(cause);
  useEffect(() => {
    if (denied || incompatible) {
      // Clear node-specific route parameters when authority is lost. Later
      // browser Back cannot mount another role or reveal discarded records.
      window.history.replaceState({}, '', '#overview');
      window.dispatchEvent(new Event('coordica-route'));
    }
  }, [denied, incompatible]);
  const [updateObservation, setUpdateObservation] = useState<UpdateObservation>({});
  const restarting = updateObservation.restart === 'pending';
  const [receipt, setReceipt] = useState<Pick<Requirement, 'id' | 'title' | 'created_at' | 'source_node_id'>>();
  const receiptPanel = useRef<HTMLElement>(null);
  const node = snapshot?.node;
  const centerURL = localConsoleURL(centerConsoleURL);
  const stale = Boolean(error);
  const canViewRequirements = !!snapshot && runnerAllows(snapshot, 'read_own_requirements');
  const canSubmit = !!snapshot && runnerAllows(snapshot, 'submit_requirement');
  const canViewRuns = !!snapshot && runnerAllows(snapshot, 'read_own_runs');
  const canViewTasks = !!snapshot && runnerAllows(snapshot, 'read_assigned_tasks');
  const activitySnapshot = snapshot && { ...snapshot, tasks: canViewTasks ? snapshot.tasks : [], assigned_task_ids: canViewTasks ? snapshot.assigned_task_ids : [] };
  const canViewTools = !!snapshot && runnerAllows(snapshot, 'read_own_capabilities');
  const requirements = canViewRequirements ? snapshot?.requirements ?? [] : [];
  const currentReceipt = canViewRequirements && page === 'leader' && receipt?.source_node_id === node?.id ? receipt : undefined;
  const snapshotRecord = currentReceipt
    ? requirements.find((item) => item.id === currentReceipt.id && item.source_node_id === currentReceipt.source_node_id)
    : requirements[0];
  const record = currentReceipt ?? (error ? undefined : snapshotRecord);
  const recordLabel = currentReceipt ? '本次提交回执' : '最新本机提交记录';
  const confirmedID = currentReceipt?.id;
  useEffect(() => {
    if (confirmedID) receiptPanel.current?.scrollIntoView?.({ block: 'nearest' });
  }, [confirmedID]);

  function navigate(next: RunnerPage, id?: string) {
    if (next === 'leader' && id) setRelated(id);
    changePage(next,id);
    document.getElementById('main-content')?.focus({ preventScroll: true });
    document.getElementById('root')?.scrollIntoView?.({ block: 'start' });
  }

  const receiptCard = <section ref={receiptPanel} className="overview-hosts runner-receipt" aria-label={recordLabel}>
    <header><h2><Icon name="idea" size={18} />{recordLabel}</h2>
      {page !== 'leader' && canViewRequirements && <button className="text-button" onClick={() => navigate('leader')}>我的提交 →</button>}
    </header>
    {record ? <RunnerRequirementReceipt key={record.id} requirement={record} centerRecord={snapshotRecord} refreshFailed={stale} />
      : <p className="overview-empty">{stale ? '暂时无法读取最新本机提交记录。' : '尚无本机提交记录。'}</p>}
  </section>;
  const heading = page === 'overview' ? (node?.name || '本机 Runner') : workspacePageName('node',page);

  return <WorkspaceWorkbench role="node" page={page} navigate={navigate} ready={!!snapshot}
    controls={<><div className="runner-status">
      <span className={`connection ${stale ? 'offline' : loading ? 'loading' : 'online'}`}>
        <span />{denied ? '无节点访问权限' : incompatible ? '无法核对本机记录'
          : stale ? restarting ? '本机正在重启，正在自动重连' : '连接异常 · 正在自动重连'
          : loading ? '正在读取本机状态' : '中心已连接'}
      </span>
      <span className="snapshot-time">{updatedAt ? `状态更新 ${time(updatedAt)}` : '等待中心记录'}</span>
      <button className="secondary" onClick={refresh}>刷新 ↻</button>
    </div>{updateSupported && <UpdateControl client={updateClient} onObservation={setUpdateObservation} />}</>}
    footer={<><span>Coordica · 本机 Runner{updateObservation.build?.tag && ` · ${updateObservation.build.tag}`}{updateObservation.build?.commit && ` · ${updateObservation.build.commit.slice(0,8)}`}</span>
      {centerURL && !denied && <details className="runner-center-access"><summary>同机中心 · 需 owner 登录</summary>
        <nav className="runner-center-links" aria-label="同机中心工作台">
          <a href={`${centerURL}/#tasks`}>中心任务池 ↗</a><a href={`${centerURL}/#requirements`}>中心需求池 ↗</a>
          <a href={`${centerURL}/#blocks`}>中心阻断管理 ↗</a><a href={`${centerURL}/#agents`}>中心 Agents 管理 ↗</a>
          <a href={`${centerURL}/#runs`}>中心运行与节点 ↗</a><a href={`${centerURL}/#connection`}>中心配置与接入 ↗</a>
        </nav>
      </details>}
    </>}
    >
    <Feedback error={error && !restarting ? `${error}${snapshot ? ' 当前显示上次成功取得的状态。' : ''}` : ''} />
    {!snapshot ? <section className="panel connection-panel">
      <Empty title={loading ? '正在读取本机活动' : denied ? '本机无权读取中心记录' : '尚未取得本机状态'}>
        {loading ? '读取中心保存的节点与执行记录。'
          : denied ? '请 Owner 核对原节点 ID 与配对状态。确认撤销后再按指引重新接入。'
          : incompatible ? '请核对两端版本和节点身份。为保护本机数据，已隐藏原记录。'
          : '首次使用请先按 Owner 的邀请完成配对。已配对请保留原数据目录，确认 Runner 正在运行，页面会自动重连。'}
      </Empty>
      {!loading && <div className="actions"><button className="primary" onClick={refresh}>重新连接</button></div>}
    </section> : <WorkspacePageSurface page={page}><div className="overview">
      <header className="overview-header">
        <div className="overview-project-name">
          <h1>{heading}</h1>
          {page !== 'overview' && <span>{node?.name}</span>}
          <span><Icon name="document" size={15} />{snapshot.project_name || '尚未登记项目'}</span>
          {stale ? page !== 'overview' && <span className="overview-stale">上次快照 · 状态待核对</span>
            : snapshot.project_paused && <span className="status warning">中心项目已暂停</span>}
          {node?.revoked && <span className="status red">已撤销</span>}
        </div>
        {page !== 'leader' && (canSubmit || !snapshot.workspace_access) && <div className="overview-header-actions">
          <button onClick={() => navigate('leader')}><Icon name="plus" size={16} />新需求</button>
        </div>}
      </header>
      {page === 'overview' && <div className="overview-layout">
        {canViewRuns && activitySnapshot && <RunnerActivity snapshot={activitySnapshot} stale={stale} showAll={() => navigate('history','')} openTask={id => navigate('tasks', id)} />}
        <div className="overview-priority">
          {canViewRequirements && receiptCard}
          {canViewTools && <DispatchHostStatus status={snapshot.dispatch_diagnostics?.status} stale={stale}/>}
          {canViewTools && <RunnerTools node={snapshot.node} stale={stale} openTools={() => navigate('agents')} />}
        </div>
        <RunnerOverviewPools snapshot={snapshot} stale={stale} navigate={navigate}/>
      </div>}
      {page === 'history' && <div className="overview-layout runner-history-page">
        {canViewRuns && activitySnapshot ? <RunnerActivity snapshot={activitySnapshot} stale={stale} taskID={focus} showHistory={() => navigate('history','')} /> : <Empty title="未授权读取执行记录"/>}
      </div>}
      {page === 'agents' && <div className="overview-layout">
        {canViewTools && <DispatchHostStatus status={snapshot.dispatch_diagnostics?.status} stale={stale}/>}
        {canViewTools ? <RunnerTools node={snapshot.node} stale={stale} localClient={client} refresh={refresh} /> : <Empty title="未授权读取本机能力"/>}
        <RunnerIdentity node={snapshot.node} stale={stale} />
      </div>}
      {page==='testing'?<RunnerOwnTests snapshot={snapshot} stale={stale} refresh={refresh}
        receipts={<RunnerPools key={page} focus={focus} snapshot={snapshot} stale={stale} page={page} navigate={navigate}/>}/>
        :<RunnerPools key={page} focus={focus} snapshot={snapshot} stale={stale} page={page} navigate={navigate}/>}
      <RunnerSubmissions visible={page === 'leader'} snapshot={snapshot} stale={stale}
        related={related} setRelated={setRelated} client={client} refresh={refresh} onReceipt={setReceipt} receipt={canViewRequirements ? receiptCard : undefined} />
    </div></WorkspacePageSurface>}
  </WorkspaceWorkbench>;
}
