import { useState } from 'react';
import type { Requirement, Task, Node, Run } from '../api.generated';
import { ApiClient } from '../api/client';
import { Empty, Feedback, reasonLabel, SectionTitle, Status, time } from '../components/ui';
import { completedTask, taskExecutionState } from './taskState';
import { matches } from './management';
import { usePoolSearch } from '../hooks/usePoolSearch';
import { routeName, useRouteField } from '../hooks/useRouteField';
import { PrepareFromRequirement } from './initialization/PreparationRequirement';
import { PoolInspection } from '../components/material/PoolInspection';
import { Glass } from '../components/material/Glass';
import { RequirementComposer } from './RequirementComposer';
import { RequirementOriginalLookup } from './RequirementOriginal';
import { RequirementLifecycle, RequirementRevisionReadback } from './RequirementLifecycle';
import { WorkHistory } from './WorkHistory';
import { activeRequirement, requirementTasks } from './requirementState';

export function Requirements({
  requirements, projectID, client, refresh, tasks = [], runs = [], nodes = [], navigate, canPrepare = false,
}: {
  projectID?: string; canPrepare?: boolean; nodes?: Node[]; tasks?: Task[]; runs?: Run[];
  navigate?: (page: 'tasks' | 'requirements', id?: string) => void;
  requirements: Requirement[]; client: ApiClient; refresh: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [notice, setNotice] = useState('');
  const search = usePoolSearch('requirements');
  const [source, setSource] = useRouteField('requirements', 'source', 'all');
  const [selected, setSelected] = useRouteField('requirements', 'id', requirements[0]?.id ?? '');
  const [linkedRevision] = useRouteField('requirements', 'revision');
  const selectRequirement = (id: string) => setSelected(id, ['revision']);
  const [history, setHistory] = useRouteField('requirements', 'history', 'all');
  const [sort, setSort] = useRouteField('requirements', 'sort', 'newest');
  const shown = requirements.filter((r) =>
    (history === 'all' || activeRequirement(r, tasks) === (history === 'active'))
    && (source === 'all' || (source === 'center' ? !r.source_node_id && !r.source : source === 'chat' ? !!r.source : r.source_node_id === source))
    && matches(search.value, [r.id, r.title, r.body, r.source_node_id, r.original_text, r.assistant_summary,
      r.source?.client_id, r.source?.session_id, r.source?.message_id]))
    .sort((a, b) => sort === 'title' ? a.title.localeCompare(b.title, 'zh-CN')
      : (sort === 'oldest' ? 1 : -1) * a.created_at.localeCompare(b.created_at));
  const requirement = requirements.find((r) => r.id === selected);
  const linkedRequirements = requirements.filter((r) => r.id !== selected && (requirement?.related_ids?.includes(r.id) || r.related_ids?.includes(selected)));
  const missingLinks = (requirement?.related_ids ?? []).filter((id) => !requirements.some((r) => r.id === id));
  const { current, historical } = requirement ? requirementTasks(requirement, tasks) : { current: [], historical: [] };
  const revision = requirement?.content_revision ?? 1;
  if (revision > 1) current.sort((a, b) => Number(b.state === 'draft') - Number(a.state === 'draft'));
  return <>
    <SectionTitle title="需求池"
      actions={<button className="primary" onClick={() => { setOpen(!open); setNotice(''); }}>{open ? '收起表单' : '记录需求 ＋'}</button>}
      filters={<div className="segmented" aria-label="列表范围">
        <button aria-pressed={history === 'all'} onClick={() => setHistory('all')}>全部</button>
        <button aria-pressed={history === 'active'} onClick={() => setHistory('active')}>活动</button>
        <button aria-pressed={history === 'history'} onClick={() => setHistory('history')}>历史</button>
      </div>} />
    <Feedback notice={notice}/>
    {open && <section className="panel">
      <RequirementComposer key={projectID} projectID={projectID} client={client} refresh={refresh} onSaved={importedID => {
        setOpen(false);
        setNotice(importedID ? '需求和规划书原件已保存。' : '需求已记录。');
        if (importedID) selectRequirement(importedID);
      }} />
    </section>}
    <div className="management-layout desktop-pool-layout">
      <div className="pool-browser">
        <div className="task-toolbar">
          <input aria-label="搜索需求" type="search" placeholder="标题、内容、来源或 ID" {...search} />
          <details className="filter-options">
            <summary>筛选与排序</summary>
            <div className="actions">
              <select aria-label="需求来源" value={source} onChange={(e) => setSource(e.target.value)}><option value="all">全部来源 · {requirements.length}</option><option value="center">中心记录</option><option value="chat">聊天来源</option>{[...new Set(requirements.flatMap((r) => r.source_node_id ? [r.source_node_id] : []))].map((id) => <option key={id} value={id}>{nodes.find((node) => node.id === id)?.name || '主机未命名'}</option>)}</select>
              <select aria-label="需求历史" value={history} onChange={(e) => setHistory(e.target.value)}><option value="all">全部需求</option><option value="active">活动需求</option><option value="history">历史 · 关联任务均已结束</option></select>
              <select aria-label="需求排序" value={sort} onChange={(e) => setSort(e.target.value)}><option value="newest">最新优先</option><option value="oldest">最早优先</option><option value="title">标题</option></select>
            </div>
          </details>
          <span className="count">{shown.length} / {requirements.length} 项</span>
        </div>
        <section className="panel table-scroll collection-list" aria-label="需求列表">{shown.length ? <table className="collection-table">
          <thead className="sr-only"><tr><th>需求</th></tr></thead>
          <tbody>{shown.map((r) => {
            const { current: linked } = requirementTasks(r, tasks);
            return <tr key={r.id}><td><Glass className={`work-card ${selected === r.id ? 'selected-record' : ''}`} radius={14}>
              <button className="collection-item" aria-label={r.title} aria-pressed={selected === r.id} onClick={() => selectRequirement(r.id)}>
                <strong>{r.title}</strong>{r.state === 'withdrawn' && <small>已撤回</small>}
                <span><small>{r.source_node_id ? nodes.find((node) => node.id === r.source_node_id)?.name || '节点来源' : r.source ? '聊天来源' : '中心记录'}</small>
                  <small>本版关联 / 已完成 <span>{linked.length} / {linked.filter((t) => completedTask(t.state)).length}</span></small></span>
              </button>
            </Glass></td></tr>;
          })}</tbody>
        </table> : <Empty title={requirements.length ? '没有匹配需求' : '需求池为空'}>调整搜索与来源，或记录要解决的问题。</Empty>}</section>
      </div>
    <PoolInspection title={requirement?.title || '需求详情'}
      outsideResults={requirement && !shown.includes(requirement) ? requirement.id : undefined}>
    <article className="panel">{requirement ? linkedRevision
      ? routeName() === 'requirements' && <RequirementRevisionReadback key={`${requirement.id}:${linkedRevision}`}
        client={client} id={requirement.id} revision={linkedRevision} />
      : <>
      <h2>{requirement.title}</h2>
      {requirement.state === 'withdrawn' && <span className="status neutral">已撤回</span>}
      <p className="muted">
        来源：{requirement.source_node_id ? nodes.find((node) => node.id === requirement.source_node_id)?.name || '节点来源'
          : requirement.source ? '聊天来源' : '中心记录'} · {time(requirement.created_at)}
      </p>
      {requirement.related_task_id && <p>Runner 提交时关联任务：<a href={"#tasks?id=" + encodeURIComponent(requirement.related_task_id)}>{requirement.related_task_id}</a></p>}
      <section className="requirement-evidence">
        <h3>{revision > 1 ? '当前需求' : requirement.original_text || requirement.assistant_summary || requirement.source_node_id ? '原始需求' : '需求正文'}</h3>
        {!requirement.source_node_id && !requirement.source && <RequirementOriginalLookup key={requirement.id} client={client} id={requirement.id} />}
        <p className="preserve-lines">{revision > 1 ? requirement.body : requirement.original_text || requirement.body}</p>
        {revision > 1 && requirement.original_text && <details>
          <summary>最初原文</summary><p className="preserve-lines">{requirement.original_text}</p>
        </details>}
        {requirement.assistant_summary && <><h3>助手摘要</h3><p className="preserve-lines">{requirement.assistant_summary}</p></>}
        {canPrepare && <PrepareFromRequirement key={requirement.id + ':' + requirement.version} requirement={requirement} client={client} />}
      </section>
      <section className="requirement-evidence">
        <h3>第 {revision} 版关联任务 · {current.length}
          {current.length > 0 && `（已完成（集成或验证） ${current.filter((t) => completedTask(t.state)).length}）`}</h3>
        {current.length ? current.map((task) => <RequirementTaskRow key={task.id} task={task} runs={runs} navigate={navigate} />) : requirement.source_node_id && requirement.state !== 'withdrawn' ? <>
          <p>本版尚未关联任务。如需实施，由 Owner 在新任务表单的「关联需求」中勾选本需求。保存草稿后仍需单独批准。</p>
          <p><a href="#tasks?id=new">打开新任务表单 →</a></p>
        </> : <p className="muted">本版尚未关联任务。</p>}
        {historical.length > 0 && <details key={`historical:${requirement.id}`}>
          <summary>历史版本任务 · {historical.length}</summary>
          {historical.map((task) => <RequirementTaskRow key={task.id} task={task} runs={runs} navigate={navigate}
            revision={task.requirement_revisions?.[requirement.id] ?? 1} />)}
        </details>}
      </section>
      <h3>关联需求 · {linkedRequirements.length + missingLinks.length}</h3>
      {linkedRequirements.map((r) => <button key={r.id} className="data-row" onClick={() => selectRequirement(r.id)}>{r.title} →</button>)}
      {missingLinks.map((id) => <a key={id} className="data-row" href={`#requirements?id=${encodeURIComponent(id)}`}>关联需求 · 快照中未提供</a>)}
      <a className="pool-detail-link" href={`#requirements?id=${encodeURIComponent(requirement.id)}`}>需求永久链接</a>
      <details>
        <summary>技术详情</summary><code>{requirement.id}</code><span>v{requirement.version}</span>
        <pre>{JSON.stringify(requirement.source, null, 2)}</pre><code>{requirement.source_node_id}</code>
      </details>
      {requirement.source && <details>
        <summary>技术详情：来源</summary>{requirement.source.client_id} / {requirement.source.session_id} / {requirement.source.message_id}
      </details>}
      <WorkHistory key={`work:${requirement.id}`} client={client} anchor={{ kind: 'requirement', id: requirement.id }} />
      <RequirementLifecycle key={requirement.id} requirement={requirement} client={client} refresh={refresh} />
    </> : <Empty title={selected ? "需求不存在于当前快照" : "选择一项需求"}>查看原始内容与实际关联任务。</Empty>}</article>
  </PoolInspection></div></>;
}

function RequirementTaskRow({ task, runs, revision, navigate }: {
  task: Task; runs: Run[]; revision?: number; navigate?: (page: 'tasks', id: string) => void;
}) {
  const state = taskExecutionState(task, runs) ?? 'execution_unknown';
  const stageOnly = state === 'executing' && (task.tool !== 'codex' || !task.codex_pilot_node_id || Boolean(task.current_candidate_id));
  const statusId = `requirement-task-state-${task.id}`;
  return <button aria-label={`${task.title} →`} aria-describedby={statusId} className="data-row"
    onClick={() => navigate?.('tasks', task.id)}>
    {task.title} <span id={statusId}>{revision !== undefined && `第 ${revision} 版 · `}{stageOnly && '任务阶段：'}<Status value={state} />
      {(state === 'cancel_requested' || state === 'lost') && ' · 未确认静止'}
      {task.hold_reason && ` · ${reasonLabel(task.hold_reason)}`}</span> →
  </button>;
}
