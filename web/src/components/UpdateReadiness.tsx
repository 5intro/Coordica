export type UpdateIssue = { code: string; kind: string; id?: string; task_id?: string; state?: string; message: string; impact: string; action: string };
export type UpdateReadiness = { phase: 'download' | 'activation'; checked_at: string; ready: boolean; blockers: UpdateIssue[]; notices: UpdateIssue[] };

const labels: Record<string, string> = { project: '项目', task: '任务', candidate: '固定候选', run: '执行', planning: 'Leader 规划', planning_run: 'Leader 规划', initialization: '初始化', initialization_operation: '初始化', intent: '发布意图', publication: '发布', delivery: '节点交付', node_delivery: '节点交付', runtime: '执行环境', system: '本机数据', receipt: '回执', runner: 'Runner', supervisor: '监督器', center: 'Center' };
const states: Record<string, string> = { active: '运行中', ready: '就绪', running: '执行中', succeeded: '执行成功', failed: '执行失败', stopped: '已停止（仍需停止回执）', lost: '失联', unknown_live: '执行存活未知', queued: '等待', cancel_requested: '已请求取消', pending_result: '等待结果', completed: '已完成', accepted: '成果已接收，待准备', ready_to_land: '固定候选待落地', prechecking: '预检中', validating: '验证中', reviewing: '复核中', landing: '正在落地', reconciling: '正在对账', rejected: '拒绝', invalidated: '已失效', landed: '已落地', prepared: '已准备', unknown: '远端结果未知', dispatching: '正在派发', needs_attention: '待核对', test: '节点自测', branch: '分支同步', pr: 'PR 交付', review_wait: '等待复核', merge: '合并中', merged: '已合并', waiting: '等待', paused: '已暂停' };
function publicID(value: unknown) {
  // Only show generated record identities, not a path, command, token or arbitrary repository value.
  return typeof value === 'string' && /^(task_|run_|cand_|candidate_|plan_|init_|op_|delivery_|node_|project_)[0-9a-f]{16,64}$/.test(value) ? value : undefined;
}
function validIssue(value: unknown): value is UpdateIssue {
  if (!value || typeof value !== 'object') return false;
  const item = value as UpdateIssue;
  return ['code', 'kind', 'message', 'impact', 'action'].every(key => typeof item[key as keyof UpdateIssue] === 'string' && (item[key as keyof UpdateIssue] as string).length <= 2048);
}
export function readinessState(value: unknown, phase: UpdateReadiness['phase']): 'ready' | 'blocked' | 'legacy' | 'unknown' {
  if (value === undefined) return 'legacy';
  if (!value || typeof value !== 'object') return 'unknown';
  const item = value as UpdateReadiness;
  if (item.phase !== phase || typeof item.ready !== 'boolean' || typeof item.checked_at !== 'string' || !Number.isFinite(Date.parse(item.checked_at)) ||
      !Array.isArray(item.blockers) || !Array.isArray(item.notices) || !item.blockers.every(validIssue) || !item.notices.every(validIssue)) return 'unknown';
  // An internally inconsistent projection must never enable activation.
  if (item.ready && item.blockers.length !== 0 || !item.ready && item.blockers.length === 0) return 'unknown';
  return item.ready ? 'ready' : 'blocked';
}

function Issue({ item }: { item: UpdateIssue }) {
  const id = publicID(item.id);
  const task = publicID(item.task_id) ?? (id?.startsWith('task_') ? id : undefined);
  return <li>
    <strong>{labels[item.kind] || '本机记录'}：{item.message}</strong>
    {id && <small>记录 <code>{id}</code></small>}
    {task && <small>关联任务 <a href={`#tasks?id=${encodeURIComponent(task)}`}>查看原任务 <code>{task}</code> →</a></small>}
    {item.state && states[item.state] && <small>当前记录状态：{states[item.state]}</small>}
    <small>影响：{item.impact}</small>
    <small>下一步：{item.action}</small>
  </li>;
}

export function UpdateReadinessDetails({ readiness, phase, canActivate }: { readiness?: UpdateReadiness; phase: UpdateReadiness['phase']; canActivate?: boolean }) {
  const state = readinessState(readiness, phase);
  if (state === 'legacy') return <section className="update-readiness">
    <strong>当前程序尚未提供结构化停机预检</strong>
    <small>{canActivate ? '旧版下载后可能立即尝试重启。先按维护说明核对项目、执行及发布回执；已暂停无需重复暂停。如果旧门禁仍拒绝，不要为安装而修改候选、删除回执或重复配对。' : '当前仅可下载校验，未确认可安全重启。普通前台或旧宿主服务需要官方维护路径。'}</small>
    <a href="https://github.com/5intro/Coordica/blob/main/examples/acceptance/UPDATE-CHANNEL.md#legacy-windows-maintenance" target="_blank" rel="noreferrer">旧版维护与更新说明 ↗</a>
  </section>;
  if (state === 'unknown') return <section className="update-readiness" role="alert">
    <strong>无法核对当前阶段的停机准备</strong>
    <small>请重新读取本机状态，暂不发起下载或安装。</small>
  </section>;
  const inspected = readiness!;
  return <section className="update-readiness">
    <strong>{phase === 'download' ? '下载前停机准备' : '安装前停机准备'}：{state === 'ready' ? '已核对，可继续' : '尚不满足'}</strong>
    <small>最近核对：{new Date(inspected.checked_at).toLocaleString('zh-CN')}</small>
    {inspected.blockers.length > 0 && <ul className="update-readiness-issues">{inspected.blockers.map((item, i) => <Issue key={i} item={item}/>)}</ul>}
    {inspected.notices.length > 0 && <div><small>可保留的记录与其他提示</small><ul className="update-readiness-issues">{inspected.notices.map((item, i) => <Issue key={i} item={item}/>)}</ul></div>}
    {state === 'ready' && canActivate && <small>实际安装前仍会重新核对停止回执、发布意图与制品，不会仅凭这次检查重启。</small>}
  </section>;
}
