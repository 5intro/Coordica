import type { NodeSnapshot, Task } from '../api.generated';
import { Empty, roleLabel, short, stateLabel, Status, time } from '../components/ui';
import { RunnerIdentity } from './RunnerTools';
import { RunnerPool, type RunnerItem } from './RunnerPool';
import { RunnerRequirementID } from './RunnerRequirementReceipt';
import { boundQueue, needsStopReceipt, runnerTaskStatus, taskWait } from './runnerState';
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
  return <>
    <small>{assigned ? '本机主责' : '本机执行记录关联'} · {task.tool} · {runnerTaskStatus(task, snapshot, stale)}</small>
    <h2>{task.title}</h2>
    <p className="preserve-lines">{task.description}</p>
    <h3>验收条件</h3>
    <p className="preserve-lines">{task.acceptance || '未记录'}</p>
    <div className="actions">
      {!stale && snapshot.workbench && <button className="primary" onClick={() => navigate('leader', task.id)}>关联此任务提需求</button>}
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
    actions={<button className="secondary" onClick={() => navigate('history')}>执行记录</button>}
    items={tasks.map(task => ({
      id: task.id, title: task.title, meta: [task.tool, runnerTaskStatus(task, snapshot, stale)].filter(Boolean).join(' · '),
      detail: <TaskInfo {...props} task={task} />,
    }))} />;
}

function BlockPool({ snapshot, navigate, focus }: Props) {
  const tasks = snapshot.tasks ?? [];
  const items: RunnerItem[] = tasks.filter(task => taskWait(task)).map(task => ({
    id: task.id, title: task.title, meta: taskWait(task), detail: <>
      <h2>{taskWait(task)}</h2>
      <p>{task.hold_reason || task.requirement_hold_reason ? '请 Owner 核对任务的阻断原因与恢复条件。' : '中心正在等待派发条件满足。'}</p>
      <button className="secondary" onClick={() => navigate('tasks', task.id)}>查看原任务</button>
    </>,
  }));
  for (const run of (snapshot.runs ?? []).filter(needsStopReceipt)) {
    items.unshift({
      id: run.id, title: tasks.find(t => t.id === run.task_id)?.title ?? '未命名任务',
      meta: [roleLabel(run.kind), stateLabel(run.state), '未确认静止'].join(' · '),
      detail: <>
        <h2>原执行尚未确认停止</h2>
        <p>保留本机数据目录，请与 Owner 核对同一 Run 的停止回执。</p>
        <code>{run.id}</code>
        <button className="secondary" onClick={() => navigate('history', run.task_id)}>查看关联执行记录</button>
      </>,
    });
  }
  return <RunnerPool items={items} focus={focus} note="仅列出本机任务的暂停、派发等待与未确认停止的执行。" empty="本机暂无已记录阻断" />;
}

function DocumentPool({ snapshot, stale, focus }: Props) {
  const shared = stale ? [] : snapshot.workbench?.shared_documents ?? [];
  const items: RunnerItem[] = shared.map(doc => ({
    id: doc.id, title: doc.title, meta: 'Owner 已共享 · v' + doc.version, detail: <>
      <h2>Owner 已共享 · v{doc.version}</h2>
      <p className="preserve-lines">{doc.body}</p>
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

export function RunnerPools(props: Props) {
  const { snapshot, page, navigate, focus } = props;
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
      return <RunnerPool focus={focus} note="仅展示本机提交的需求。可将回执 ID 提供给 Owner 核对。" empty="尚无本机需求"
        items={(snapshot.requirements ?? []).map(r => ({
          id: r.id, title: r.title, meta: [r.state === 'withdrawn' ? '已撤回' : '已记录', time(r.created_at)].join(' · '),
          detail: <>
            <small>本机提交 · v{r.version} · {time(r.created_at)}</small>
            <h2>{r.title}</h2><p className="preserve-lines">{r.body}</p>
            {r.related_task_id && (tasks.has(r.related_task_id)
              ? <button className="text-button" onClick={() => navigate('tasks', r.related_task_id)}>关联任务 · {taskName(r.related_task_id)} →</button>
              : <p>原关联任务当前不可见。</p>)}
            <RunnerRequirementID id={r.id} />
          </>,
        }))} />;
    case 'tasks': return <TaskPool {...props} />;
    case 'blocks': return <BlockPool {...props} />;
    case 'documents': return <DocumentPool {...props} />;
    case 'candidates':
      return <RunnerPool focus={focus} note="仅展示由本机执行产生的候选。审批与集成由 Owner 在中心处理。" empty="尚无本机候选回执"
        items={[...(workbench?.reviews ?? [])].reverse().map(r => ({
          id: r.id, title: taskName(r.task_id), meta: stateLabel(r.state) + ' · ' + short(r.commit),
          detail: <>
            <h2>候选审查 <Status value={r.state} /></h2>
            <p>评审结论：{r.verdict ? stateLabel(r.verdict) : '尚无记录'}</p>
            <h3>固定提交</h3><code>{r.commit || '未记录'}</code>
            <details><summary>候选 ID</summary><code>{r.id}</code></details>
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
