import { useEffect, useState } from 'react';
import type { DSHResumeAuthorization, DSHResumeDecision, Run, Task } from '../api.generated';
import { ApiClient, ApiError, messageOf } from '../api/client';
import { Feedback } from '../components/ui';
import { useAction } from '../hooks/useAction';
import { DSHFollowup } from './DSHFollowup';

const states: Record<string, { title: string; detail: string }> = {
  evidence_verified: { title: '证据已核验，等待授权', detail: '授权仅供原 Runner 使用一次。记录授权时不会发送续接请求。' },
  authorized: { title: '已授权，等待原 Runner 执行', detail: '在原 Runner 的终端执行下方命令，再刷新本记录。' },
  resume_requested: { title: '已请求，等待原 Runner 领取', detail: '原 Runner 仍需校验本机证据。刷新可查看回执。' },
  claim_recorded: { title: '已记录领取，未发送续接请求', detail: '此记录只确认领取。原 Runner 无法再使用这份授权执行续接。' },
  resume_pending: { title: '已领取，续接结果待确认', detail: '尚无续接回执。请在原 Runner 查验本机记录，勿重新派发任务。' },
  resume_not_sent: { title: '未发送续接请求', detail: '原 Runner 已确认没有发出原生续接请求。' },
  resume_confirmed: { title: '续接已确认，进程已关闭', detail: '原 Runner 已收到同一会话的续接和关闭回执。' },
  resume_unknown: { title: '续接结果未知', detail: 'Center 未收到可确认续接及关闭的回执。请在原 Runner 查验，勿重新派发任务。' },
};

type ReadState = { kind: 'loading' | 'pending' } | { kind: 'error'; message: string } |
  { kind: 'record'; record: DSHResumeAuthorization };

export function latestDSHResumeRun(task: Task, runs: Run[]): Run | undefined {
  return runs.find((run) => run.task_id === task.id && run.generation === task.generation &&
    run.kind === 'implement' && run.tool === 'dsh' && (run.state === 'stopped' || run.state === 'lost'));
}

function matchesRecord(record: DSHResumeAuthorization, task: Task, run: Run): boolean {
  const evidence = record?.evidence;
  const scope = evidence?.scope;
  if (!record?.id || record.task_id !== task.id || !scope || scope.run_id !== run.id || scope.node_id !== run.node_id ||
      scope.run_generation !== run.generation || scope.run_version !== run.version || scope.task_version !== task.version ||
      !scope.binding_id || scope.binding_generation !== 1 || !Number.isSafeInteger(scope.binding_version) || scope.binding_version < 1 ||
      !Number.isSafeInteger(evidence.link_revision) || evidence.link_revision < 1 || !Object.hasOwn(states, record.state)) return false;
  if (!['resume_confirmed', 'resume_not_sent', 'resume_unknown'].includes(record.state)) return !record.result;
  if (record.result?.state !== record.state) return false;
  return record.state !== 'resume_confirmed' || Boolean(record.result.command_id && record.result.release_id);
}

export function DSHResume({ task, run, client, nodeName, workbenchResume = false, prepareFollowup = false, sendFollowup = false }: {
  task: Task; run: Run; client: ApiClient; nodeName?: string; workbenchResume?: boolean; prepareFollowup?: boolean; sendFollowup?: boolean;
}) {
  const path = `/dsh-resume-authorizations/${encodeURIComponent(run.id)}`;
  const quiet = run.state === 'stopped' && run.quiescent;
  const [state, setState] = useState<ReadState>({ kind: 'loading' });
  const [refresh, setRefresh] = useState(0);
  const readAgain = () => { setState({ kind: 'loading' }); setRefresh((value) => value + 1); };
  const action = useAction(readAgain);
  useEffect(() => {
    if (!quiet) return;
    const controller = new AbortController();
    void client.read<DSHResumeAuthorization>(path, controller.signal).then((record) => {
      if (!controller.signal.aborted) setState({ kind: 'record', record });
    }, (error: unknown) => {
      if (controller.signal.aborted) return;
      if (error instanceof ApiError && error.status === 404 && error.code === 'not_found') setState({ kind: 'pending' });
      else setState({ kind: 'error', message: messageOf(error) });
    });
    return () => controller.abort();
  }, [client, path, quiet, refresh]);

  const record = state.kind === 'record' && matchesRecord(state.record, task, run) ? state.record : undefined;
  const presentation = record ? states[record.state] : undefined;
  const resourcesHeld = ['reserved_no_send', 'reserved_dispatch_possible'].includes(record?.followup?.resource_hold?.state ?? '');
  const resumeHelp = resourcesHeld ? '第二问资源仍在预留中，请查看下方回执。' :
    workbenchResume && record?.state === 'authorized' ? '点击下方按钮，由原 Runner 领取这份授权。' : presentation?.detail;
  function submit(execute: boolean) {
    const expected = execute ? 'authorized' : 'evidence_verified';
    if (!quiet || record?.state !== expected || execute && !workbenchResume) return;
    const decision: DSHResumeDecision = { evidence_id: record.id, expected_link_revision: record.evidence.link_revision };
    const operation = execute ? 'request-execution' : 'authorize';
    const notice = execute ? '已提交续接请求，请查看原 Runner 的领取和结果。' : '已记录原 DSH 会话的续接授权。';
    void action.execute(() => client.write(`${path}/${operation}`, decision), notice);
  }

  return <section className="detail-section" aria-label="续接原 DSH 会话">
    <h3>续接原 DSH 会话</h3>
    <p>原 Runner：{nodeName || '未命名主机'} · <a href={`#runs?id=${encodeURIComponent(run.id)}`}>查看原 Run</a></p>
    {!quiet ? <p role="status">原运行未确认停止，无法授权续接。</p> : <>
      {state.kind === 'loading' && <p role="status">正在读取续接记录…</p>}
      {state.kind === 'pending' && <p role="status">待核验：原 Run 尚无通过 Center 核验的本机证据。</p>}
      {state.kind === 'error' && <Feedback error={`无法读取续接记录。${state.message}`} />}
      {state.kind === 'record' && !presentation && <Feedback error="续接记录与当前任务或原 Run 不一致，请刷新查看。" />}
      {presentation && <><p role="status"><strong>{presentation.title}</strong></p><p className="muted">{resumeHelp}</p></>}
      {record?.state === 'authorized' && !workbenchResume && !resourcesHeld && <details>
        <summary>原 Runner 终端命令</summary>
        <p>将目录占位符替换为原 Runner 数据目录的绝对路径。</p>
        <code>coordica runtime-session dsh assignment-resume --paired-runner-data &quot;&lt;原 Runner 数据目录&gt;&quot; --run {run.id}</code>
      </details>}
      <div className="actions">
        {record?.state === 'evidence_verified' && <button type="button" className="primary" disabled={action.busy} onClick={() => submit(false)}>授权一次原会话续接</button>}
        {record?.state === 'authorized' && workbenchResume && !resourcesHeld && <button type="button" className="primary" disabled={action.busy}
          onClick={() => submit(true)}>在原 Runner 续接</button>}
        <button type="button" className="secondary" disabled={action.busy || state.kind === 'loading'} onClick={readAgain}>刷新续接记录</button>
      </div>
      {record && <DSHFollowup key={record.id} record={record} task={task} client={client} action={action} enabled={workbenchResume} prepare={prepareFollowup} send={sendFollowup} />}
      <Feedback {...action} />
    </>}
  </section>;
}
