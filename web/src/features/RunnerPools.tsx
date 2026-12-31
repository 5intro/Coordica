import type { NodeSnapshot } from '../api.generated';
import { Empty, Status } from '../components/ui';
import { taskDisplayState } from './taskState';
import { RunnerIdentity } from './RunnerTools';
import type { RunnerPage } from './WorkspaceNavigation';

type Props = { snapshot: NodeSnapshot; stale: boolean; page: RunnerPage; navigate: (page: RunnerPage) => void };

export function RunnerPools({ snapshot, stale, page, navigate }: Props) {
  const workbench = snapshot.workbench;
  const tasks = snapshot.tasks ?? [];
  const requirements = snapshot.requirements ?? [];
  const reviews = workbench?.reviews ?? [];
  const documents = workbench?.documents ?? [];
  const tests = workbench?.tests ?? [];
  const taskName = (id: string) => tasks.find(task => task.id === id)?.title ?? id;
  const note = stale ? '显示上次确认的本机记录，当前状态待核对。' : '仅展示本节点获授权的记录；中心专属操作由 Owner 处理。';
  const unavailable = <Empty title="此中心版本未提供详情">更新中心后重新连接，旧版本不会扩大本机权限。</Empty>;
  switch (page) {
    case 'requirements':
      return <section className="panel"><p>{note}</p><button className="primary" onClick={() => navigate('leader')}>向 Leader 提要求</button>
        {requirements.length ? <div className="requirement-grid">{requirements.map(r => <article className="panel" key={r.id}>
          <h2>{r.title}</h2><Status value={r.state ?? 'active'} /><p className="preserve-lines">{r.body}</p>
          {r.related_task_id && <p>关联任务：{taskName(r.related_task_id)}</p>}<details><summary>回执 ID</summary><code>{r.id}</code></details>
        </article>)}</div> : <Empty title="尚无本机需求">提交后在此查看中心记录。</Empty>}</section>;
    case 'tasks':
      return <section className="panel"><p>{note}</p><button className="secondary" onClick={() => navigate('history')}>执行记录</button>
        {tasks.length ? <div className="requirement-grid">{tasks.map(t => <article className="panel" key={t.id}><h2>{t.title}</h2>
          <Status value={stale ? 'execution_unknown' : taskDisplayState(t, snapshot.runs ?? [])} /><p>{t.description}</p>{t.dispatch_wait_reason && <Status value={t.dispatch_wait_reason} />}
          <details><summary>验收条件与任务 ID</summary><p>{t.acceptance}</p><code>{t.id}</code></details></article>)}</div>
          : <Empty title="本机尚无任务">任务获授权后才会出现在这里。</Empty>}</section>;
    case 'candidates':
      return <section className="panel"><p>{note}</p>{!workbench ? unavailable : reviews.length ?
        <div className="requirement-grid">{reviews.map(r => <article className="panel" key={r.id}><h2>{taskName(r.task_id)}</h2>
          <Status value={r.state} /><p>评审结论：{r.verdict || '尚无记录'}</p><details><summary>候选提交及 ID</summary><code>{r.commit}<br />{r.id}</code></details></article>)}</div>
        : <Empty title="尚无本机候选回执">本机执行产生的候选会显示在此。</Empty>}</section>;
    case 'blocks': {
      const held = tasks.filter(t => Boolean(t.hold_reason || t.requirement_hold_reason));
      const unresolved = (snapshot.runs ?? []).filter(r => !r.quiescent && ['lost', 'cancel_requested'].includes(r.state));
      return <section className="panel"><p>{note}</p>{held.map(t => <article className="panel" key={t.id}><h2>{t.title}</h2><Status value={t.hold_reason || t.requirement_hold_reason || 'blocked'} /></article>)}
        {unresolved.map(r => <article className="panel" key={r.id}><h2>{taskName(r.task_id)}</h2><Status value={r.state} /><p>原执行尚未确认停止，请与 Owner 核对回执。</p></article>)}
        {!held.length && !unresolved.length && <Empty title="本机暂无已记录阻断">这里只查看本机相关阻断。</Empty>}</section>;
    }
    case 'documents':
      return <section className="panel"><p>{note}</p>
        {!stale && (workbench?.shared_documents ?? []).map(d => <article className="panel" key={d.id}><h2>{d.title}</h2>
          <p>Owner 已共享 · v{d.version}</p><p className="preserve-lines">{d.body}</p><details><summary>版本摘要</summary><code>{d.digest}</code></details></article>)}
        {stale && <p>无法确认当前共享权限，已隐藏共享正文。</p>}
        {!workbench ? unavailable : documents.length ?
        <div className="requirement-grid">{documents.map(d => <article className="panel" key={d.id}><h2>{d.title}</h2>
          <p>已确认补充文档 · v{d.version}</p><p>关联需求：{requirements.find(r => r.id === d.requirement_id)?.title ?? d.requirement_id}</p>
          <p>如需文档正文，请向 Owner 申请。</p></article>)}</div> : <Empty title="本机暂无线索相关文档">已确认的本机需求补充文档会在此显示。</Empty>}</section>;
    case 'testing':
      return <section className="panel"><p>{note}</p>{!workbench ? unavailable : tests.length ?
        <div className="requirement-grid">{tests.map(t => <article className="panel" key={t.id}><h2>{taskName(t.task_id)}</h2>
          <p>{t.passed} 项通过 · {t.failed} 项失败</p><details><summary>固定提交与回执</summary><code>{t.commit || '未记录'}<br />{t.id}</code></details></article>)}</div>
        : <Empty title="尚无本机测试回执">测试结果由中心记录，不根据执行状态推断通过。</Empty>}</section>;
    case 'settings':
      return <section className="overview-layout"><RunnerIdentity node={snapshot.node} stale={stale} /><div className="panel"><h2>本机配置与接入</h2><p>{note}</p>
        <p>配对后保留原本机数据目录、身份及连接配置。需要改变节点权限或工具选择时请联系 Owner。</p><button className="secondary" onClick={() => navigate('agents')}>工具与诊断</button>
        <button className="secondary" onClick={() => navigate('history')}>执行记录</button></div></section>;
    default: return null;
  }
}
