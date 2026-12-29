import { LeaderEntry } from './leader/LeaderEntry';
import { requirementTasks } from './requirementState';
import { duration, reasonLabel, roleLabel, stateLabel, Status } from '../components/ui';
import { useState, type ReactNode } from 'react';
import { PoolRow } from '../components/material/PoolRow';
import { Glass } from '../components/material/Glass';
import { Icon, type IconName } from '../components/material/icons';
import { DetailPanel } from '../components/material/DetailPanel';
import { WorkItemPanel, type WorkTarget } from './WorkItemPanel';
import type { Run, Snapshot, Task } from '../api.generated';
import type { Page } from '../App';
import { ProjectBrief } from './OverviewHighlights';
import { blockRecords, currentWork, protectedCandidate } from './management';
import './overview.css';
import { awaitingFirstClaimInSnapshot, currentTaskRun, firstClaimLabel, observedRunState, taskExecutionState, terminalTask } from './taskState';

type Entry = { id: string; title: string; detail: string; status: ReactNode; page: Page; target: string };
const candidateLabels: Record<string, string> = {
  reviewing: '待审 / 审中', ready_to_land: '审查通过 · 待集成',
};
const attentionPreview = 4;

function overviewRun(task: Task, snapshot: Snapshot, stale: boolean): Run | undefined {
  if (stale) return;
  const run = currentTaskRun(task, snapshot.runs);
  if (!run?.node_id || run.tool !== task.tool) return;
  if (task.verification ? run.kind !== 'verification' : run.kind !== 'implement') return;
  if (task.tool === 'codex' && task.codex_pilot_node_id && run.node_id !== task.codex_pilot_node_id) return;
  return run;
}

function overviewTaskState(task: Task, snapshot: Snapshot, stale: boolean, run?: Run): string {
  if (task.state === 'executing') {
    if (stale) return 'execution_unknown';
    if (run && !run.quiescent && currentWork(run)) return activityState(run);
    if (run?.quiescent && (run.state === 'stopped' || run.state === 'failed')) return run.state;
    const stopped = taskExecutionState(task, snapshot.runs ?? []);
    if (stopped === 'stopped' || stopped === 'failed') return stopped;
    return 'execution_unknown';
  }
  if (!stale && !task.hold_reason && awaitingFirstClaimInSnapshot(task, snapshot.runs)) return 'awaiting_first_claim';
  return task.state;
}

function requirementStatus(current: Task[], states: ReadonlyMap<string, string>): string {
  if (current.length === 0) return '本版待规划';
  const values = new Set(current.map((task) => states.get(task.id)));
  if (values.has('cancel_requested') || values.has('lost')) return '本版停止未确认';
  if (values.has('draft')) return '本版待批准';
  if (values.has('running')) return '本版正在执行';
  if (values.has('starting')) return '本版启动中';
  if (values.has('awaiting_first_claim')) return '本版待领取';
  if (values.has('claimed_unconfirmed')) return '本版已领取 · 执行待核对';
  if (values.has('execution_unknown')) return '本版执行待核对';
  return '本版有任务';
}

function activityState(run: Run): string {
  // The Center records its own checks without a Runner claim or progress report.
  return run.node_id === 'center' && run.state === 'running' ? 'center_running' : observedRunState(run);
}

function runStatus(state: string): string {
  if (state === 'center_running') return '中心运行中';
  if (state === 'ready') return '待执行';
  if (state === 'lost') return '失联 · 未确认静止';
  if (state === 'cancel_requested') return '停止未确认';
  if (state === 'running') return '正在执行 · 已上报活动';
  if (state === 'claimed_unconfirmed') return '已领取 · 执行待核对';
  return stateLabel(state);
}

function taskRowDetail(task: Task, snapshot: Snapshot, snapshotStale: boolean, run?: Run): string {
  if (task.hold_reason) return `阻断原因：${reasonLabel(task.hold_reason)}`;
  if (run && currentWork(run) && !run.quiescent) {
    const node = snapshot.nodes?.find((item) => item.id === run.node_id);
    if (run.node_id === 'center') return '中心程序执行';
    return `执行主机：${node?.name ?? '主机未命名'}`;
  }
  if (awaitingFirstClaimInSnapshot(task, snapshot.runs)) {
    return snapshotStale ? '领取状态待核对' : firstClaimLabel(task, snapshot.nodes);
  }
  if (task.state !== 'awaiting_integration') {
    return task.current_run_id || task.state === 'ready' ? '运行详情待核对' : '尚未分配运行实例';
  }

  const candidate = snapshot.candidates?.find((item) => item.id === task.current_candidate_id && item.task_id === task.id);
  if (!candidate) return '当前候选详情待核对';
  if (candidate.state === 'accepted') return '等待构建候选';
  if (candidate.state === 'reviewing') {
    if (!candidate.commit) return '当前候选的固定版本待核对';
    const review = candidate.review;
    if (review?.candidate === candidate.commit) return `当前候选 · ${stateLabel(review.verdict)}`;
    return '候选已提交，待独立评审结论';
  }
  return `当前候选 · ${stateLabel(candidate.state)}`;
}

type Props = { snapshot: Snapshot; snapshotStale?: boolean; navigate: (page: Page, id?: string) => void; onNewRequirement?: () => void };

export function Overview({ snapshot, snapshotStale = false, navigate, onNewRequirement }: Props) {
  const [selection, setSelection] = useState<WorkTarget[]>([]);
  const [showTodos, setShowTodos] = useState(false);
  const attentionTitle = snapshotStale ? '上次待办' : '需要你处理';
  function inspect(page: Page, id: string) {
    if (['requirements', 'tasks', 'candidates', 'blocks', 'runs'].includes(page)) setSelection([{ page, id }]);
    else navigate(page, id);
  }
  const project = snapshot.project;
  if (!project) return <div className="overview"><h1>尚无项目</h1><p>等待中心提供项目快照。</p></div>;
  const tasks = snapshot.tasks ?? [];
  const runs = snapshot.runs ?? [];
  const live = runs.filter((run) => !run.quiescent && currentWork(run));
  const candidates = (snapshot.candidates ?? []).filter((candidate) => !!candidate.commit && ['reviewing', 'ready_to_land'].includes(candidate.state));
  const blocks = blockRecords(snapshot);
  const taskTitle = (id: string) => tasks.find((task) => task.id === id)?.title ?? '未命名任务';
  const taskRuns = new Map(tasks.map((task) => [task.id, overviewRun(task, snapshot, snapshotStale)]));
  const taskStates = new Map(tasks.map((task) => [task.id, overviewTaskState(task, snapshot, snapshotStale, taskRuns.get(task.id))]));
  const pending = tasks.filter((task) => !terminalTask(task.state));
  const requirements = (snapshot.requirements ?? []).filter((requirement) => requirement.state !== 'withdrawn')
    .map((requirement) => ({ requirement, ...requirementTasks(requirement, tasks) }))
    .filter(({ current }) => !current.length || current.some((task) => !terminalTask(task.state)));
  const waiting = pending.filter((task) => taskStates.get(task.id) === 'awaiting_first_claim');
  const pools: { icon: IconName; title: string; page: Page; entries: Entry[]; empty: string; hint: string }[] = [
    {
      icon: 'idea', title: '需求池', page: 'requirements', empty: '暂无活动需求', hint: '在「新需求」中记录想法或导入规划书。',
      entries: requirements.map(({ requirement, current }) => ({
        id: requirement.id, title: requirement.title,
        detail: snapshot.nodes?.find((node) => node.id === requirement.source_node_id)?.name
          || (requirement.source_node_id ? '节点来源' : requirement.source ? '聊天' : '中心记录'),
        status: requirementStatus(current, taskStates), page: 'requirements', target: requirement.id,
      })),
    },
    {
      icon: 'task', title: '任务池', page: 'tasks', empty: '暂无活动任务', hint: '在任务池创建草稿，确认范围后再批准。',
      entries: pending.map((task) => {
        const state = taskStates.get(task.id) ?? task.state;
        return {
          id: task.id, title: task.title, detail: taskRowDetail(task, snapshot, snapshotStale, taskRuns.get(task.id)),
          status: state === 'awaiting_first_claim' ? '待领取' : runStatus(state), page: 'tasks', target: task.id,
        };
      }),
    },
    {
      icon: 'review', title: '审查池', page: 'candidates', empty: '暂无活动候选', hint: '候选生成后，在这里跟进审查与集成。',
      entries: candidates.map((candidate) => ({
        id: candidate.id, title: taskTitle(candidate.task_id), detail: `固定版本 ${candidate.commit.slice(0, 12)}`,
        status: candidateLabels[candidate.state], page: 'candidates', target: candidate.id,
      })),
    },
    {
      icon: 'block', title: '阻断池', page: 'blocks', empty: '暂无阻断', hint: '范围、预算和执行异常可在这里核对。',
      entries: blocks.map((block) => ({
        id: block.id, title: block.task?.title || reasonLabel(block.reason), detail: reasonLabel(block.reason),
        status: block.decision ? '待决策' : reasonLabel(block.source), page: 'blocks', target: block.id,
      })),
    },
  ];
  // Block records already deduplicate server decisions and their source holds.
  const decisions: Entry[] = [];
  const interventions: Entry[] = [];
  for (const block of blocks.filter((block) => !!block.decision || block.id.startsWith('run:') || block.id.startsWith('candidate:') && candidates.some((candidate) => candidate.id === block.target && candidate.state === 'ready_to_land' && protectedCandidate(snapshot, candidate)))) {
    const entries = block.decision ? decisions : interventions;
    entries.push({ id: block.id, title: block.task?.title || reasonLabel(block.reason), detail: reasonLabel(block.reason),
      status: block.decision ? '待决策' : '待人工核验', page: block.decision ? 'blocks' : block.page, target: block.decision ? block.decision.id : block.target });
  }
  const decisionRuns = new Set(blocks.flatMap((block) => block.decision?.source_kind === 'run' ? [block.decision.source_id] : []));
  for (const run of live) {
    if (run.state !== 'cancel_requested' || decisionRuns.has(run.id) || interventions.some((entry) => entry.page === 'runs' && entry.target === run.id)) continue;
    interventions.push({ id: `run:${run.id}`, title: taskTitle(run.task_id), detail: '查看原 Run 的停止回执',
      status: snapshotStale ? '上次记录 · 停止未确认' : '停止未确认', page: 'runs', target: run.id });
  }
  const todos = [...interventions.filter((entry) => entry.page === 'runs'), ...decisions,
    ...interventions.filter((entry) => entry.page !== 'runs')];
  if (snapshot.initialization && snapshot.initialization.status !== 'initialized') todos.push({ id: 'initialization', title: '完成项目初始化', detail: '核对基线与初始化状态', status: '待处理', page: 'initialization', target: '' });
  for (const task of pending.filter((task) => task.state === 'draft')) todos.push({ id: `approve:${task.id}`, title: task.title, detail: '核对任务契约后批准执行', status: '待批准', page: 'tasks', target: task.id });
  const activeHosts = new Set(live.map((run) => run.node_id));
  const registered = snapshot.nodes ?? [];
  const activeNodes = registered.filter((node) => activeHosts.has(node.id));
  const otherNodes = registered.filter((node) => !activeHosts.has(node.id));
  const otherPreview = otherNodes.slice(0, Math.max(0, 3 - activeNodes.length));
  // Center and unrecognized IDs still have evidence, but are not registered Runners.
  const extras = [...activeHosts].filter((id) => !activeNodes.some((node) => node.id === id));
  const shownHosts = [
    ...activeNodes.map((node) => ({ id: node.id, node })),
    ...extras.map((id) => ({ id, node: undefined })),
    ...otherPreview.map((node) => ({ id: node.id, node })),
  ];
  function link(page: Page, label: string, id?: string) {
    return <a href={`#${page}${id ? `?id=${encodeURIComponent(id)}` : ''}`} onClick={(event) => { event.preventDefault(); navigate(page, id); }}>{label}</a>;
  }
  function row(entry: Entry) {
    return <li key={entry.id}><Glass className="work-card" radius={14}><button className="overview-row" onClick={() => inspect(entry.page, entry.target)}><strong>{entry.title}</strong><span className="overview-row-meta"><span className="overview-state">{entry.status}</span><small>{entry.detail}</small></span></button></Glass></li>;
  }
  return <div className="overview">
    <header className="overview-header">
      <div className="overview-project-name">
        <h1>{project.name}</h1>
        {snapshotStale ? <span className="overview-stale">上次快照 · 状态待核对</span>
          : project.paused ? <Status value="paused" /> : <span>未暂停</span>}
        {project.target_branch && <span><Icon name="code" size={15} />{project.target_branch}</span>}
      </div>
      <div className="overview-header-actions">
        <a href="#requirements" aria-label="提交需求" onClick={(event) => {
          event.preventDefault();
          if (onNewRequirement) onNewRequirement();
          else navigate('requirements', undefined);
        }}><Icon name="plus" size={16} />新需求</a>
      </div>
    </header>
    <div className="overview-layout">
      <ProjectBrief snapshot={snapshot} stale={snapshotStale} />
      <div className="overview-priority">
        {todos.length > 0 && <section className="overview-todos" aria-label="人工待办">
          <div className="overview-todo-heading">
            <h2><Icon name="spark" size={17} />{attentionTitle} <span>{todos.length}</span></h2>
            {todos.length > attentionPreview && <button className="text-button" onClick={() => setShowTodos(true)}>查看全部</button>}
          </div>
          <ul>{todos.slice(0, attentionPreview).map((entry) => {
            const content = <>
              <span className="overview-attention-status">{entry.status}</span>
              <span><strong>{entry.title}</strong><small>{entry.detail}</small></span>
              <span className="overview-attention-arrow" aria-hidden="true">→</span>
            </>;
            return <li key={entry.id}>{entry.page === 'runs'
              ? <a className="overview-attention-row" href={`#runs?id=${encodeURIComponent(entry.target)}`} onClick={(event) => {
                if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
                event.preventDefault();
                navigate('runs', entry.target);
              }}>{content}</a>
              : <button className="overview-attention-row"
                onClick={() => entry.page === 'blocks' ? navigate(entry.page, entry.target) : inspect(entry.page, entry.target)}>
                {content}
              </button>}
            </li>;
          })}</ul>
        </section>}
        <aside className="overview-hosts" aria-label="主机运行动态">
          <header><h2><Icon name="agents" size={18} />{snapshotStale ? '上次执行记录' : '执行概况'}
            {registered.length > 0 && <span>已登记 {registered.length} 台</span>}
          </h2>{link('agents', otherNodes.length > otherPreview.length ? '查看全部主机' : '管理主机')}</header>
          {!registered.length && !snapshotStale && <a className="overview-pair" href="#connection">
            <Icon name="link" size={20} />
            <span><strong>接入 Runner</strong><small>为队友的电脑准备一次性配对配置</small></span>
            <Icon name="arrow" size={17} />
          </a>}
          {waiting.length > 0 && <section className="overview-queue" aria-label="已批准，尚未领取">
            <h3>已批准，尚未领取 <span>{waiting.length}</span></h3>
            <ul>{waiting.slice(0, 2).map((task) => <li key={task.id}>
              <button className="overview-queue-item" onClick={() => inspect('tasks', task.id)}>
                <strong>{task.title}</strong>
                {task.codex_pilot_node_id && !project.paused && <small>{firstClaimLabel(task, snapshot.nodes)}</small>}
              </button>
            </li>)}</ul>
            {waiting.length > 2 && link('tasks', '查看任务池 →')}
          </section>}
          {shownHosts.length ? <div className="overview-host-list">{shownHosts.map(({ id, node }) => {
            const work = live.filter((run) => run.node_id === id);
            const name = id === 'center' ? '中心程序执行' : node?.name || '主机未命名';
            return <section className="overview-host" key={id} aria-label={name}>
              <div className="overview-host-title">
                <h3>{name}</h3>
                {!node && id !== 'center' && <small>登记待核对</small>}
                {node && !node.revoked && node.capacity > 0 && <small>配置并发 {node.capacity}</small>}
                {node?.revoked ? <span>已撤销</span> : !work.length && <span>{snapshotStale ? '运行状态待核对' : '无活动运行记录'}</span>}
              </div>
              {work.length ? <ul>{work.slice(0, 2).map((run) => <li key={run.id}>
                <button className="overview-run" onClick={() => inspect('runs', run.id)}>
                  <strong>{taskTitle(run.task_id)}</strong>
                  <span><small>{run.tool} · {roleLabel(run.kind)} · {duration(run.elapsed_seconds)}</small>
                    <span>{snapshotStale ? '运行状态待核对' : runStatus(activityState(run))}</span></span>
                </button>
              </li>)}</ul> : node?.revoked && <p className="overview-empty">暂无运行实例</p>}
              {work.length > 2 && link('agents', `查看其余 ${work.length - 2} 项活动`)}
            </section>;
          })}</div> : <p className="overview-empty">{snapshotStale ? '运行状态待核对' : '尚无主机或运行记录'}</p>}
        </aside>
        <LeaderEntry snapshot={snapshot} stale={snapshotStale} />
      </div>
      <div className="overview-pools">{[pools.slice(0, 2), pools.slice(2)].map((pair, rowIndex) =>
        <PoolRow row={rowIndex} count={Math.max(...pair.map((pool) => pool.entries.length))} key={rowIndex}>
          {pair.map((pool) => <section className="overview-pool-group" key={pool.page} data-pool={pool.page} aria-label={pool.title}>
            <header>
              <h2>
                <Icon name={pool.icon} size={17} />
                {link(pool.page, pool.title)}
                <span aria-label={`${pool.title}活动总数`}>{pool.entries.length}</span>
              </h2>
            </header>
            <div className="overview-pool pool-well">{pool.entries.length ? <ul>{pool.entries.map(row)}</ul> : <div className="overview-pool-empty">
              <Icon name={pool.icon} size={22} />
              <span>{snapshotStale ? '上次没有记录，待核对' : pool.empty}</span>
              {!snapshotStale && <small>{pool.hint}</small>}
            </div>}</div>
          </section>)}
        </PoolRow>)}</div>
    </div>
    <details className="overview-management"><summary>项目管理</summary><nav className="overview-tools" aria-label="项目管理入口">{link('initialization', '初始化')}{link('planning', 'Leader 规划与咨询')}{link('automation', '自动化')}{link('runs', '运行与恢复')}{link('audit', '审计历史')}{link('settings', '项目设置')}</nav></details>
    {selection.length > 0 && <WorkItemPanel snapshot={snapshot} snapshotStale={snapshotStale} target={selection.at(-1)!}
      onClose={() => setSelection([])}
      open={(target) => setSelection((previous) => [...previous, target])}
      back={selection.length > 1 ? () => setSelection((previous) => previous.slice(0, -1)) : undefined}
      navigate={(page, id) => { setSelection([]); navigate(page, id); }}/>}
    {showTodos && <DetailPanel title={attentionTitle} onClose={() => setShowTodos(false)}>
      <h2>{attentionTitle}</h2>
      <ul className="overview-todo-list">{todos.map((entry) => <li key={entry.id}>
        <Glass className="work-card" radius={14}>
          <button onClick={() => { setShowTodos(false); navigate(entry.page, entry.target); }}>
            <strong>{entry.title}</strong><span>{entry.status}</span><small>{entry.detail}</small>
          </button>
        </Glass>
      </li>)}</ul>
    </DetailPanel>}
  </div>;
}
