import { artifactTypeLabel, DeliveryFacts, deliveryStatus } from './DeliveryOutcome';
import type { NodeSnapshot, Task } from '../api.generated';
import { NetworkSettings, RepositoryNetworkStatus } from './NetworkSettings';
import { runnerAllows } from '../api/workspaceAccess';
import { WorkspaceRecordFacts } from '../components/WorkspaceRecords';
import { Empty, short, stateLabel, Status } from '../components/ui';
import { RunnerIdentity } from './RunnerTools';
import { RunnerPool, type RunnerItem } from './RunnerPool';
import { DispatchTaskStatus, dispatchTaskHeadline } from './DispatchDiagnostics';
import { RunnerRequirementID } from './RunnerRequirementReceipt';
import { boundQueue, runnerHumanDecision, runnerTaskStatus, taskWait } from './runnerState';
import type { RunnerPage } from './WorkspaceNavigation';

type Props = {
  snapshot: NodeSnapshot;
  stale: boolean;
  page: RunnerPage;
  focus?: string;
  navigate: (page: RunnerPage, id?: string) => void;
};

function TaskInfo({ task, snapshot, stale, navigate }: Props & { task: Task }) {
  const runs = snapshot.runs?.filter(run => run.task_id === task.id) ?? [];
  const review = snapshot.workbench?.reviews?.filter(item => item.task_id === task.id).at(-1);
  const test = snapshot.workbench?.tests?.filter(item => item.task_id === task.id).at(-1);
  const assigned = snapshot.assigned_task_ids?.includes(task.id);
  const historical = snapshot.historical_task_ids?.includes(task.id);
  const outcome=deliveryStatus(task);
  return <>
    <small>{historical ? '仅保留本机历史执行' : assigned ? '本机主责' : '本机执行记录关联'} · {task.tool} · {runnerTaskStatus(task, snapshot, stale)}</small>
    {!historical && <DispatchTaskStatus raw={task.state} stale={stale} assessments={snapshot.dispatch_diagnostics?.task_assessments?.[task.id]}/>}
    {!historical && <p>交付类型：{artifactTypeLabel(task)}</p>}
    <WorkspaceRecordFacts title={task.title} body={historical ? '此任务已离开本机当前授权范围。保留原执行回执，不显示后续任务内容。' : task.description}>
      {!historical && <WorkspaceRecordFacts bodyTitle="验收条件" body={task.acceptance || '未记录'} />}
    </WorkspaceRecordFacts>
    {!historical && outcome && outcome.original_node_id===snapshot.node.id && <DeliveryFacts task={task} state={outcome} run={runs.find(r=>r.id===outcome.source_run_id && r.node_id===snapshot.node.id)} host={snapshot.node.name} stale={stale}/>}
    <div className="actions">
      {!stale && snapshot.workbench && runnerAllows(snapshot, 'submit_requirement') && <button className="primary" onClick={() => navigate('leader', task.id)}>关联此任务提需求</button>}
      {runs.length > 0 && <button className="secondary" onClick={() => navigate('history', task.id)}>查看本任务执行记录 · {runs.length}</button>}
      {review && <button className="secondary" onClick={() => navigate('candidates', review.id)}>查看审查回执</button>}
      {test && <button className="secondary" onClick={() => navigate('testing', test.id)}>查看测试回执</button>}
    </div>
    <details><summary>任务 ID</summary><code>{task.id}</code></details>
  </>;
}

function TaskPool(props: Props) {
  const { snapshot, stale, navigate, focus } = props;
  const queue = boundQueue(snapshot);
  const pending = new Set(queue.map(task => task.id));
  const tasks = [...queue, ...(snapshot.tasks ?? []).filter(task => !pending.has(task.id)).reverse()];
  const note = !snapshot.project_name ? '请 Owner 在中心登记项目。'
    : !snapshot.workbench ? '兼容模式 · 当前中心仅提供本机执行关联的任务，无法核对领取前的绑定。'
    : '已绑定的任务由 Runner 自动领取。领取后请核对活动上报与停止回执。';
  return <RunnerPool focus={focus} empty="本机尚无任务" note={note}
    actions={runnerAllows(snapshot, 'read_own_runs') && <button className="secondary" onClick={() => navigate('history')}>执行记录</button>}
    items={tasks.map(task => ({
      id: task.id, title: task.title, meta: [task.tool, (!stale && task.state === "ready" && !snapshot.historical_task_ids?.includes(task.id) && dispatchTaskHeadline(snapshot.dispatch_diagnostics?.task_assessments?.[task.id])) || runnerTaskStatus(task, snapshot, stale)].filter(Boolean).join(' · '),
      detail: <TaskInfo {...props} task={task} />,
    }))} />;
}

function BlockPool({ snapshot, navigate, focus }: Props) {
  const tasks = snapshot.tasks ?? [];
  const items: RunnerItem[] = tasks.filter(runnerHumanDecision).map(task => ({
    id: task.id, title: task.title, meta: taskWait(task), detail: <>
      <WorkspaceRecordFacts title={taskWait(task)} body={task.hold_reason || task.requirement_hold_reason ? '请 Owner 核对任务的阻断原因与恢复条件。' : '中心正在等待派发条件满足。'} />
      <button className="secondary" onClick={() => navigate('tasks', task.id)}>查看原任务</button>
    </>,
  }));
  return <RunnerPool items={items} focus={focus} note="需要 Owner 或 Leader 决定的本机任务；等待和执行异常在任务池及执行记录查看。" empty="本机暂无需要人工决策的事项" />;

}

function DocumentPool({ snapshot, stale, focus }: Props) {
  const shared = stale ? [] : snapshot.workbench?.shared_documents ?? [];
  const items: RunnerItem[] = shared.map(doc => ({
    id: doc.id, title: doc.title, meta: 'Owner 已共享 · v' + doc.version, detail: <>
      <WorkspaceRecordFacts title={'Owner 已共享 · v' + doc.version} body={doc.body} />
      <details><summary>版本摘要</summary><code>{doc.digest}</code></details>
    </>,
  }));
  for (const doc of snapshot.workbench?.documents ?? []) {
    if (shared.some(d => d.id === doc.id && d.version === doc.version)) continue;
    items.push({
      id: doc.id, title: doc.title, meta: '补充文档 · v' + doc.version, detail: <>
        <h2>已确认补充文档 · v{doc.version}</h2>
        <p>关联需求：{snapshot.requirements?.find(r => r.id === doc.requirement_id)?.title ?? '当前不可见'}</p>
        <p>如需查看此版本正文，请向 Owner 申请共享。</p>
      </>,
    });
  }
  return <RunnerPool items={items} focus={focus} empty={stale ? '暂无可核对的文档回执' : '本机暂无共享文档或补充文档回执'}
    note={stale ? '无法确认当前共享权限，已隐藏共享正文。' : '仅展示 Owner 明确共享给本机的版本正文和本机需求的补充文档回执。'} />;
}

export function RunnerPools(input: Props) {
  const source = input.snapshot;
  const allowed = {
    assigned: runnerAllows(source, 'read_assigned_tasks'),
    runs: runnerAllows(source, 'read_own_runs'),
    requirements: runnerAllows(source, 'read_own_requirements'),
    receipts: runnerAllows(source, 'read_own_receipts'),
    documents: runnerAllows(source, 'read_shared_documents'),
    capabilities: runnerAllows(source, 'read_own_capabilities'),
  };
  const props: Props = { ...input, snapshot: {
    ...source,
    tasks: (source.tasks ?? []).filter(task =>
      source.runs?.some(run => run.node_id === source.node.id && run.task_id === task.id) &&
      (source.assigned_task_ids?.includes(task.id) ? allowed.assigned : allowed.runs)),
    assigned_task_ids: allowed.assigned ? source.assigned_task_ids : [],
    historical_task_ids: allowed.runs ? source.historical_task_ids : [],
    runs: allowed.runs ? source.runs : [],
    requirements: allowed.requirements ? source.requirements : [],
    workbench: source.workbench && { ...source.workbench,
      claimed_requirements: allowed.requirements ? source.workbench.claimed_requirements : [],
      reviews: allowed.receipts ? source.workbench.reviews : [],
      tests: allowed.receipts ? source.workbench.tests : [],
      documents: allowed.receipts ? source.workbench.documents : [],
      shared_documents: allowed.documents ? source.workbench.shared_documents : [],
    },
  } };
  const { snapshot, page, navigate, focus } = props;
  if ((page === 'requirements' && !allowed.requirements)
    || (['tasks', 'blocks'].includes(page) && !allowed.assigned && !allowed.runs)
    || (['candidates', 'testing'].includes(page) && !allowed.receipts)
    || (page === 'documents' && !allowed.documents && !allowed.receipts)
    || (page === 'settings' && !allowed.capabilities)) {
    return <section className="panel"><Empty title="当前节点没有此页面的读取权限">请联系 Owner 核对节点授权。</Empty></section>;
  }
  const workbench = snapshot.workbench;
  const tasks = new Map(snapshot.tasks?.map(task => [task.id, task.title]));
  const taskName = (id: string) => tasks.get(id) ?? '未命名任务';
  if (!workbench && ['documents', 'testing', 'candidates'].includes(page)) {
    return <section className="panel">{snapshot.project_name
      ? <Empty title="此中心版本未提供详情">兼容模式下仍可查看本机执行记录及提交普通需求。请联系 Owner 核对两端版本。</Empty>
      : <Empty title="尚未登记项目">请联系 Owner 在中心完成项目设置。</Empty>}</section>;
  }
  switch (page) {
    case 'requirements':
      return <RunnerPool focus={focus} note="仅展示本机实际领取任务时获准的固定需求版本。自行提交的回执请前往向 Leader 提要求。" empty="尚无已领取任务的需求回执"
        items={(snapshot.workbench?.claimed_requirements ?? []).filter(r => tasks.has(r.task_id)).map(r => ({
          id: r.task_id + ':' + r.requirement_id + ':' + r.content_revision, title: r.title,
          meta: '领取时固定版本 · v' + r.content_revision + ' · ' + taskName(r.task_id),
          detail: <>
            <small>实际领取关联 · v{r.content_revision}</small>
            <WorkspaceRecordFacts title={r.title} body={r.body} />
            <button className="text-button" onClick={() => navigate('tasks', r.task_id)}>关联任务 · {taskName(r.task_id)} →</button>
            <RunnerRequirementID id={r.requirement_id} />
            <details><summary>原领取 Run ID</summary><code>{r.run_id}</code></details>
          </>,
        }))} />;
    case 'tasks': return <>{snapshot.repository_network_issue&&<RepositoryNetworkStatus issue={snapshot.repository_network_issue}/>}<TaskPool {...props} /></>;
    case 'blocks': return <BlockPool {...props} />;
    case 'documents': return <DocumentPool {...props} />;
    case 'candidates':
      return <RunnerPool focus={focus} note="仅展示本机实际领取的独立审查与本机开发产生的候选回执。最终审批和合并按项目授权处理。" empty="尚无本机候选回执"
        items={[...(workbench?.reviews ?? [])].reverse().map(r => ({
          id: r.id, title: taskName(r.task_id), meta: stateLabel(r.state) + ' · ' + short(r.commit),
          detail: <>
            <h2>候选审查 <Status value={r.state} /></h2>
            <p>评审结论：{r.verdict ? stateLabel(r.verdict) : '尚无记录'}</p>
            <h3>固定提交</h3><code>{r.commit || '未记录'}</code>
            <details><summary>{r.run_id === r.id ? '审查 Run ID 与固定候选' : '候选 ID'}</summary><code>{r.id}</code>{r.run_id === r.id && r.candidate_id && <code>{r.candidate_id}</code>}</details>
            {workbench?.tests?.some(test => test.id === r.id && test.commit === r.commit && test.task_id === r.task_id) &&
              <button className="secondary" onClick={() => navigate('testing', r.id)}>查看此候选的测试回执</button>}
          </>,
        }))} />;
    case 'testing':
      return <RunnerPool focus={focus} note="仅展示中心记录的检查数。执行结束或没有检查项均不能证明验收通过。" empty="尚无本机测试回执"
        items={[...(workbench?.tests ?? [])].reverse().map(t => ({
          id: t.id, title: taskName(t.task_id), meta: (t.failed ? t.failed + ' 项失败' : t.passed ? t.passed + ' 项通过' : '无检查项') + ' · ' + short(t.commit),
          detail: <>
            <h2>{t.passed} 项通过 · {t.failed} 项失败</h2>
            <h3>固定提交</h3><code>{t.commit || '未记录'}</code>
            <details><summary>回执 ID</summary><code>{t.id}</code></details>
            {workbench?.reviews?.some(r => r.id === t.id && r.commit === t.commit && r.task_id === t.task_id) &&
              <button className="secondary" onClick={() => navigate('candidates', t.id)}>查看此候选的审查回执</button>}
          </>,
        }))} />;
    case 'settings':
      return <section className="overview-layout">
        <div className="panel runner-detail">
          <h2>本机配置与接入</h2>
          <NetworkSettings />
          {snapshot.repository_network_issue&&<RepositoryNetworkStatus issue={snapshot.repository_network_issue}/>}
          <p>首次接入请向 Owner 领取本机专用邀请，在终端完成配对。打开 Runner 启动时打印的本机地址。</p>
          <p>重启时沿用原节点数据目录和证书。暂时离线时页面会自动重连，无需重复配对或再次提交需求。</p>
          <p>如遇无权限，请 Owner 核对右侧节点 ID。变更模型、思考强度和调度权限需要 Owner 在中心操作。</p>
          <div className="actions">
            <button className="secondary" onClick={() => navigate('agents')}>工具与诊断</button>
            <button className="secondary" onClick={() => navigate('history')}>执行记录</button>
          </div>
        </div>
        <RunnerIdentity node={snapshot.node} stale={props.stale} />
      </section>;
    default: return null;
  }
}
