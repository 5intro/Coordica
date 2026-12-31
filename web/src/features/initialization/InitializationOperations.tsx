import { useState } from 'react';
import { MAX_RUN_DURATION_SECONDS } from '../../api.generated';
import type { AutomationSettings, Initialization, WorkReference } from '../../api.generated';
import { ApiError } from '../../api/client';
import { Feedback, Field } from '../../components/ui';
import type { PreparationControls, PreparationState } from './types';
import { LeaderSelector } from './LeaderSelector';
import { useLeaderConfiguration } from './useLeaderConfiguration';
import { leaderModelLabel } from './leaderLabels';

const labels: Record<string, string> = {
  draft: '尚未准备', analyzing: 'Leader 正在分析', interview: '有问题待回答',
  awaiting_owner: '项目约定待确认', initialized: '项目约定已确认',
};
const guidance: Record<string, string> = {
  draft: '暂停项目并结束当前执行后，开始分析或访谈。',
  analyzing: '分析结果将保存在这里，关闭页面不影响执行。',
  interview: '回答下方问题，也可在已连接的中心交互层继续同一轮访谈。',
  awaiting_owner: '审阅草案与原始回答，再确认项目约定。',
  initialized: '这里保留已确认约定。开发目标需另行授权，当前调度设置不变。',
};

const failureGuidance: Record<string, [string, string]> = {
  timeout: ['分析超时', '调整本轮时限后明确重试。'],
  cancelled: ['分析已取消', '确认没有未结算执行后再开始。'],
  source_read: ['源码读取失败', '核对仓库、目标提交和本机只读访问权限。'],
  snapshot_prepare: ['快照准备失败', '核对临时目录及本机权限。'],
  sandbox: ['原生沙箱预检失败', '核对 CLI 版本与已安装沙箱配置，不降低只读限制。'],
  sandbox_configuration: ['原生沙箱配置不可用', '核对该 CLI 支持的 Windows 原生沙箱配置，不切换到无沙箱。'],
  sandbox_access: ['执行环境读取核验失败', '在相同工作目录和同一只读沙箱内核对文件回读，而非仅核对版本。'],
  sandbox_readonly_violation: ['只读限制核验失败', '停止使用当前执行环境，核对原生只读配置。'],
  startup_encoding: ['启动脚本编码或入口异常', '核对实际 EXE/CMD 入口和本机脚本编码，不改变权限。'],
  network: ['执行环境网络连接失败', '核对实际 Leader 子进程网络与代理配置；不显示凭据。'],
  execution_environment: ['实际执行环境未就绪', '先核对原生沙箱、工作目录和启动入口，再明确重试。'],
  missing_read_evidence: ['未获得所需源码读取证据', '核对实际只读执行环境，确认读取路径后重新分析。'],
  approval: ['读取审批失败', '核对原生工具的只读沙箱与非交互配置。'],
  malformed_result: ['分析输出结构不符合约定', '核对 Leader 工具与模型，再明确重新分析。'],
  leader_failed: ['Leader 执行失败', '查看 Leader 活动中的脱敏状态，检查本机工具配置。'],
  source_changed: ['分析输入已变化', '重新核对源需求或固定提交。'],
  authorization: ['授权已变化', '重新核对中心凭据及项目授权。'],
  stop_unconfirmed: ['停止未确认', '必须先核验进程及子进程已停止。'],
  stale_policy: ['项目政策或版本已变化', '重新核对当前项目约定与暂停状态。'],
};
const stageLabels: Record<string, string> = {
  preflight: '启动预检', source_read: '源文件读取', snapshot_prepare: '快照准备', leader: 'Leader 分析',
  source_reconcile: '源码复核', validation: '结果校验', settlement: '停止核验', unknown: '未记录阶段',
};
export function InitializationOperations({ project, current, client, action,
  sourceSelected = false, sourceReference, onClearSource,
}: PreparationState & PreparationControls & {
  sourceSelected?: boolean; sourceReference?: WorkReference; onClearSource?: () => void;
}) {
  const [timeoutInput, setTimeoutInput] = useState('');
  const timeout = Number(timeoutInput);
  const timeoutValid = Number.isSafeInteger(timeout) && timeout > 0 && timeout <= MAX_RUN_DURATION_SECONDS;
  const retryTimedOut = current?.status === 'draft' && current?.operation_state === 'failed' && current?.operation_timed_out && !sourceSelected;
  const [choice, setChoice] = useState<{ kind: 'new' | 'existing' }>();
  const [existingSourceStamp, setExistingSourceStamp] = useState<string>();
  const kind = sourceSelected ? 'new' : choice?.kind ?? (current?.kind === 'new' ? 'new' : 'existing');
  const needsExistingSource = !!sourceReference && sourceReference.stamp === existingSourceStamp;
  const analyzing = current?.status === 'analyzing';
  const unknown = current?.operation_state === 'unknown_live';
  const [leaderOpened, setLeaderOpened] = useState(false);
  const leader = useLeaderConfiguration(client, leaderOpened);
  async function analyze() {
    if (sourceSelected && !sourceReference) return;
    const submitted = choice;
    const selected = leader.draft;
    const accepted = await action.execute(async () => {
      try {
        await client.write<Initialization>('/initialization/analyze', {
          expected_version: current?.version ?? 0, kind,
          ...(sourceReference && { source_requirement: sourceReference }),
          ...(selected && { leader: selected, leader_version: leader.configuration?.version }),
          ...(timeoutInput && timeoutValid && { timeout_seconds: timeout }),
        });
      } catch (error) {
        if (sourceReference && error instanceof ApiError && error.code === 'existing_source_required') {
          setExistingSourceStamp(sourceReference.stamp);
        }
        throw error;
      }
    }, sourceReference ? '来源已绑定。访谈请求已登记，未授权开发任务。' : '只读分析请求已登记。未授权任何开发任务。');
    if (accepted) {
      setChoice((latest) => latest === submitted ? undefined : latest);
      if (selected) leader.accepted(selected);
      if (sourceReference) onClearSource?.();
    }
  }
  async function retryAnalysis() {
    if (!current || !retryTimedOut || !timeoutValid) return;
    await action.execute(() => client.write('/initialization/analyze', {
      expected_version: current.version, kind: current.kind,
      retry_operation_id: current.operation_id, timeout_seconds: timeout,
    }), '原分析已结算；使用新时限重新分析，未授权开发任务。');
  }
  function openExistingSource() {
    setChoice({ kind: 'existing' });
    onClearSource?.();
  }
  async function saveLeader() {
    const submitted = leader.draft;
    if (!submitted || !leader.configuration) return;
    await action.execute(async () => {
      const settings = await client.write<AutomationSettings>('/leader/configuration', {
        expected_version: leader.configuration!.version, selection: submitted,
      });
      if (!Number.isSafeInteger(settings.version) || settings.leader_tool !== submitted.tool ||
        settings.leader_model !== submitted.model || (settings.leader_reasoning_effort ?? '') !== (submitted.reasoning_effort ?? '')) {
        throw new Error('Leader 保存回执不完整，请保留选择并重试。');
      }
      leader.accepted(submitted, settings);
    }, 'Leader 已保存；项目暂停和自动化设置未改变。');
  }
  return (
    <section className="panel" aria-labelledby="initialization-status">
      <h2 id="initialization-status">{current?.status === 'draft' && current.operation_failure_code ? '分析未完成' : labels[current?.status ?? 'draft']}</h2>
      <p role="status">{current?.source_requirement && current.status === 'interview'
      ? '在此回答问题并继续当前访谈。' : guidance[current?.status ?? 'draft']}</p>
      {kind === 'existing' && <p className="muted">
        只读分析读取固定提交的源码。这里尚未验证中心能否从项目仓库克隆。
        {!project.repository_url.includes('://') && '本地项目仓库请使用完整克隆，确认 Git 对象齐全后再批准执行。'}
      </p>}
      {current?.leader && <p className="muted">本轮 Leader：{current.leader.tool} · {leaderModelLabel(current.leader.model)}
        {current.leader.reasoning_effort ? ` · ${current.leader.reasoning_effort}` : ''}</p>}
      {!project.checks?.length && <p role="status">当前尚无有效检查：可以先访谈，确认项目约定前请配置真实检查。</p>}
      {current?.operation_timeout_seconds ? <p className="muted">本轮实际时限：{current.operation_timeout_seconds} 秒</p> : null}
      {current?.operation_failure_code && failureGuidance[current.operation_failure_code] && <div role="status">
        <strong>{failureGuidance[current.operation_failure_code][0]}</strong>
        <p>阶段：{stageLabels[current.operation_failure_stage ?? 'unknown'] ?? '未记录阶段'} · 已用 {current.operation_elapsed_seconds ?? 0} 秒 · 重试 {Math.max(0, (current.operation_attempt ?? 1) - 1)} / {current.operation_max_retries ?? 0}</p>
        <p>{failureGuidance[current.operation_failure_code][1]}</p>
      </div>}
      {current?.detail && <p className="muted">{current.detail}</p>}
      <Field label="本次分析时限（秒）" hint="留空使用系统默认；调整用于本次初始化及后续反馈，不修改全局设置。">
        <input type="number" min={1} max={MAX_RUN_DURATION_SECONDS} step={1} value={timeoutInput}
          disabled={action.busy || analyzing || unknown} onChange={event => setTimeoutInput(event.target.value)} />
      </Field>
      {retryTimedOut && <button type="button" className="primary" disabled={action.busy || !project.paused || !timeoutValid}
        onClick={() => void retryAnalysis()}>调整时限并重新分析</button>}
      <details open={!current?.kind}>
        <summary>{current?.status === 'initialized' ? '重新分析项目' : '分析选项'}</summary>
        <Field label="项目输入类型" hint="已有仓库分析固定提交；新项目通过访谈补齐需求与架构。">
          <select value={kind} disabled={sourceSelected} onChange={(event) => setChoice({ kind: event.target.value === 'new' ? 'new' : 'existing' })}>
            <option value="existing">已有仓库 · 固定提交只读分析</option>
            <option value="new">新项目 · 需求与架构访谈</option>
          </select>
        </Field>
        <details onToggle={(event) => { if (event.currentTarget.open) setLeaderOpened(true); }}>
          <summary>Leader 工具与模型</summary>
          <LeaderSelector leader={leader} disabled={action.busy} />
          <button type="button" className="secondary" disabled={action.busy || leader.loading || !leader.draft || !leader.valid}
            onClick={() => void saveLeader()}>保存 Leader 供交互层使用</button>
        </details>
      </details>
      <button className="primary" disabled={action.busy || !project.paused || analyzing || unknown || needsExistingSource ||
        sourceSelected && (!sourceReference || !!current?.approved_version) ||
        !!timeoutInput && !timeoutValid ||
        !!leader.draft && (!leader.valid || leader.loading || !leader.configuration)}
        onClick={() => void analyze()}>
        {sourceSelected ? '用这版需求开始访谈' : current?.status === 'initialized'
          ? '暂停后重新初始化（使旧任务授权失效）' : current?.source_requirement
          ? '开始不关联需求的初始化' : '打开项目并请求只读初始化'}
      </button>
      {needsExistingSource && <button type="button" className="secondary" onClick={openExistingSource}>
        前往已有仓库分析
      </button>}
      {analyzing && !unknown && (
        <button className="secondary" disabled={action.busy} onClick={() => void action.execute(
          () => client.write('/initialization/cancel', { expected_version: current.version }),
          '已请求取消；实际停止仍需进程回执。',
        )}>取消当前分析</button>
      )}
      {unknown && current && <StopEvidenceForm key={current.operation_id} current={current} client={client} action={action} />}
    </section>
  );
}

function StopEvidenceForm({ current, client, action }: PreparationControls & { current: Initialization }) {
  const [evidence, setEvidence] = useState('');
  const [version, setVersion] = useState(current.operation_version);
  const [error, setError] = useState('');
  return (
    <form onSubmit={(event) => {
      event.preventDefault();
      if (version !== current.operation_version) {
        setError('分析执行已变化，请重新核验当前进程并填写记录。'); return;
      }
      void action.execute(() => client.write('/initialization/confirm-stopped', {
        expected_version: version, evidence,
      }), '停止核验已登记，需重新分析。');
    }}>
      <Field label="实际停止检查记录" hint="请在原主机检查分析进程及子进程；超时不能作为停止证据。">
        <textarea required value={evidence} onChange={(event) => {
          if (!evidence) setVersion(current.operation_version);
          setEvidence(event.target.value);
        }} />
      </Field>
      <Feedback error={error} />
      <button className="secondary" disabled={action.busy || !evidence.trim()}>登记 Owner 停止核验</button>
    </form>
  );
}
