export type UpdateIssue = { code: string; kind: string; id?: string; task_id?: string; state?: string; message: string; impact: string; action: string };
export type UpdateReadiness = { phase: 'download' | 'activation'; checked_at: string; ready: boolean; blockers: UpdateIssue[]; notices: UpdateIssue[] };

const labels: Record<string, string> = { project: '项目', task: '任务', candidate: '固定候选', run: '执行', planning: 'Leader 规划', initialization: '初始化', intent: '发布意图', publication: '发布', delivery: '节点交付', receipt: '回执', runner: 'Runner', supervisor: '监督器', center: 'Center' };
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
  const task = publicID(item.task_id);
  return <li>
    <strong>{labels[item.kind] || '本机记录'}：{item.message}</strong>
    {id && <small>记录 <code>{id}</code></small>}
    {task && task !== id && <small>关联任务 <code>{task}</code></small>}
    <small>影响：{item.impact}</small>
    <small>下一步：{item.action}</small>
  </li>;
}

export function UpdateReadinessDetails({ readiness, phase, canActivate }: { readiness?: UpdateReadiness; phase: UpdateReadiness['phase']; canActivate?: boolean }) {
  const state = readinessState(readiness, phase);
  if (state === 'legacy') return <section className="update-readiness">
    <strong>当前程序尚未提供结构化停机预检</strong>
    <small>{canActivate ? '旧版下载后可能立即尝试重启。先按维护说明核对项目、执行及发布回执；暂停本身不代表任务已安全停止。' : '当前仅可下载校验，未确认可安全重启。'}</small>
    <a href="https://github.com/5intro/Coordica/blob/main/examples/acceptance/UPDATE-CHANNEL.md" target="_blank" rel="noreferrer">旧版维护与更新说明 ↗</a>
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
