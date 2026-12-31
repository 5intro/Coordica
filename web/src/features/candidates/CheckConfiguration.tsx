import type { Candidate, Check, Project, Run, Snapshot, Task } from '../../api.generated';
import { ApiClient } from '../../api/client';
import { Feedback } from '../../components/ui';
import { useAction } from '../../hooks/useAction';

const configurationFailures: Record<string, string> = {
  check_outputs: '检查输出不符合声明（未声明生成文件）',
  check_configuration: '检查命令或输入配置无效',
  check_start: '检查进程未能启动',
};

export function pythonNoBytecode(checks: readonly Check[]): Check[] {
  // Only propose a documented interpreter switch, not changes to the tests,
  // scopes, output paths, executable, or protected files.
  return checks.map(check => {
    const command = check.command.replace(/\\/g, '/').split('/').at(-1)?.toLowerCase() ?? '';
    const args = check.args ?? [];
    const launcher = command === 'py' || command === 'py.exe';
    if ((!launcher && !/^python(?:[0-9]+(?:\.[0-9]+)?)?(?:\.exe)?$/.test(command)) ||
        !args.length || args.includes('-B')) return check;
    const selector = /^-(?:[23](?:\.[0-9]+)?(?:-(?:32|64))?|V:[A-Za-z0-9._/-]+)$/;
    const position = launcher && selector.test(args[0]) ? 1 : 0;
    if (args.length <= position || (launcher && !position && (/^(?:-V:|-2|-3)/.test(args[0])
      || ['-0', '-0p', '--list', '--list-paths', '-V', 'install', 'uninstall', 'list', 'help'].includes(args[0])))) return check;
    return { ...check, args: [...args.slice(0, position), '-B', ...args.slice(position)] };
  });
}

function failureRun(candidate: Candidate, task: Task, runs: Run[]) {
  const related = runs.filter(run => run.task_id === task.id);
  const latest = related.filter(run => run.generation === task.generation);
  if (latest.length !== 1 || related.some(run => run.generation > task.generation)) return;
  const [run] = latest;
  if (run.kind === 'validation' && run.candidate_id === candidate.id && run.base === candidate.commit
    && run.authorization_version === candidate.authorization_version && run.policy_version === candidate.policy_version
    && run.baseline_version === candidate.baseline_version && run.baseline_digest === candidate.baseline_digest
    && candidate.check_plan?.digest && run.check_plan_digest === candidate.check_plan.digest
    && run.state === 'failed' && run.quiescent && !!run.finished_at && !!configurationFailures[run.failure_kind ?? '']) return run;
}

export function CheckConfiguration({ candidate, snapshot, client, refresh }: {
  candidate: Candidate; snapshot: Snapshot; client: ApiClient; refresh: () => void;
}) {
  const action = useAction(refresh);
  const task = snapshot.tasks?.find(item => item.id === candidate.task_id);
  const project = snapshot.project;
  if (!task || task.hold_reason !== 'check_configuration' || task.current_candidate_id !== candidate.id
      || candidate.state !== 'rejected') return null;
  const run = failureRun(candidate, task, snapshot.runs ?? []);
  const supported = (snapshot as Snapshot & { check_parameter_revision_supported?: boolean }).check_parameter_revision_supported === true;
  const current = !!run && !!project && !task.current_run_id && task.state === 'awaiting_integration'
    && task.approved_version > 0 && candidate.authorization_version === task.authorization_version
    && candidate.baseline_version === task.baseline_version && candidate.baseline_digest === task.baseline_digest
    && candidate.policy_version === project.policy_version;
  const checks = project?.checks ?? [];
  const revised = pythonNoBytecode(checks);
  const changes = checks.flatMap((check, index) => revised[index] !== check ? [{ before: check, after: revised[index] }] : []);
  const pythonOutput = run?.failure_kind === 'check_outputs' && /__pycache__|\.pyc\b/.test(run.detail + ' ' + candidate.detail);
  const newerPolicy = !!candidate.check_plan && (project?.test_policy_version ?? 0) > candidate.check_plan.policy_version;
  const save = async () => {
    if (!project || !current || !supported || !project.paused || !pythonOutput || !changes.length ||
      !window.confirm('确认仅为 Python 检查命令增加 -B？已停止且尚未开始审查的其他固定候选也将重新验证，历史记录保留；已有审查、批准或外部交付的候选会阻止此次修订。不改测试内容、已确认基线、输出声明或任务范围。')) return;
    await action.execute(async () => {
      const receipt = await client.write<Project>('/project/check-parameters', {
        expected_version: project.version, checks: revised, protected_paths: project.protected_paths,
      });
      if (receipt.id !== project.id || receipt.policy_version !== project.policy_version
        || (receipt.test_policy_version ?? 0) <= (project.test_policy_version ?? 0)
        || !receipt.paused) throw Error('检查参数回执无法核对。请刷新项目状态，不要重复授权。');
    }, '检查参数修订已登记。保持原候选，请先恢复项目再明确请求重新验证。');
  };
  const retry = async () => {
    if (!project || !current || !supported || project.paused || !newerPolicy ||
      !window.confirm('确认重新验证原固定候选？历史失败保留，重新执行门禁及独立审查，不重新派发开发任务。')) return;
    await action.execute(async () => {
      const receipt = await client.write<Task>(`/tasks/${encodeURIComponent(task.id)}/retry-checks`, { expected_version: task.version });
      if (receipt.id !== task.id || receipt.current_candidate_id !== candidate.id || receipt.hold_reason === 'check_configuration')
        throw Error('重验回执无法核对，请刷新任务后查看当前状态。');
    }, '已请求重新验证原固定候选。尚未通过门禁或进入主线。');
  };
  return <section className="detail-section" aria-label="检查配置阻断">
    <h3>检查配置阻断（不是开发失败）</h3>
    <p>{run ? configurationFailures[run.failure_kind!] : '原检查运行证据不完整，暂不能重新验证。'}</p>
    {run && <><p className="preserve-lines">{run.detail}</p><a href={`#runs?id=${encodeURIComponent(run.id)}`}>查看原失败检查运行</a></>}
    <p>即使检查命令以 exit 0 结束，也必须满足固定源码与生成文件声明。原候选 <code>{candidate.commit}</code> 保留，不应将生成缓存当作代码修复或扩大任务范围。</p>
    {pythonOutput && <p>Python 缓存可使用 <code>python -B</code>（参数放在脚本或 <code>-m</code> 前）避免普通导入生成字节码。也可按实际情况显式声明精确的生成目录；不得全局忽略文件或已跟踪源码变化。</p>}
    {supported && current && pythonOutput && changes.length > 0 && <>
      <p>以下是仅改变解释器参数的项目级修订。请先暂停项目并确认所有执行已停止。已停止且尚未开始审查的其他固定候选也会重新验证；已有审查、批准或外部交付时须先处理。</p>
      {changes.map(({ before, after }) => <div key={before.name}><strong>{before.name}</strong>
        <p>原命令：<code>{before.command} {JSON.stringify(before.args)}</code></p>
        <p>修订后：<code>{after.command} {JSON.stringify(after.args)}</code></p></div>)}
      <button type="button" className="secondary" disabled={!project?.paused || action.busy} onClick={() => void save()}>确认 Python -B 参数修订</button>
    </>}
    {!supported && <p className="muted">当前中心未声明支持固定候选参数修订与重验。请更新中心；不会自动重验。</p>}
    {supported && current && <>
      <p>{newerPolicy ? '检查政策已修订。请恢复项目后手动重验。' : '等待 Owner 修正检查配置并生成新的检查政策版本。'}</p>
      <button type="button" className="secondary" disabled={!newerPolicy || !!project?.paused || action.busy} onClick={() => void retry()}>重新验证原固定候选</button>
    </>}
    <Feedback {...action} />
  </section>;
}
