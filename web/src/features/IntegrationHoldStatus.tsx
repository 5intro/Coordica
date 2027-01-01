import type { Candidate, Snapshot } from '../api.generated';
import { short, time } from '../components/ui';
import { integrationHold, integrationHoldCurrent, integrationReasonLabel, integrationStageLabel } from './integrationHoldModel';

type Props = {
  candidate: Candidate;
  snapshot: Snapshot;
  refresh: () => void;
  surface: 'candidate' | 'task';
  stale?: boolean;
};

export function IntegrationHoldStatus({candidate,snapshot,refresh,surface,stale=false}:Props) {
  const hold = integrationHold(candidate);
  if (!hold) return null;
  const current = integrationHoldCurrent(candidate,hold);
  const unknownWrite = hold.stage === 'remote_write_unknown';
  const issue = hold.shared_repository ? snapshot.repository_network_issue : undefined;
  const historical = ['landed','invalidated','cancelled','rejected','failed'].includes(candidate.state);
  const activeRecord = current && !historical && !stale;
  const retryLabel = activeRecord ? unknownWrite ? '下一次自动对账' : '下一次自动重试' : '记录中的原计划时间';
  const intentID = hold.intent_id && /^intent_[A-Za-z0-9_-]{1,96}$/.test(hold.intent_id) ? hold.intent_id : undefined;
  return <section className="detail-section" aria-label="发布等待与对账">
    <h3>{!activeRecord && '上次记录：'}{integrationStageLabel(hold.stage)}</h3>
    {(!current || stale || historical) && <p className="hold" role="status">此等待记录不是已核对的当前活动版本；仅保留证据，刷新后再核对。</p>}
    {unknownWrite ? <p className="hold">已有远端写入请求或尚未核销的发布意图，结果未知。不能视为已成功，也不能视为未写入。保留原意图和固定候选保护，只核对远端主线及对应 PR，不重新推送或重复合并。</p>
      : hold.stage === 'pre_intent_query' ? <p>本次读取远端主线失败，未因该次读取发起新的落地推送或合并。原主线旧值只能作为版本证据，不能冒充最新主线。</p>
      : hold.stage === 'pre_intent_gate' ? <p>落地前置条件等待核验，本次尚未发起落地推送或合并请求；已有外部记录仍需按其事实核对。</p>
      : hold.stage === 'prepare' || hold.stage === 'validate' ? <p>准备或验证阶段暂未完成，不能把既有主线旧值视为最新，也不能据此声称发布成功。</p>
      : <p>中心尚未提供可识别的当前阶段，不推定是否已经发起远端操作。</p>}
    <dl className="facts">
      <dt>等待原因</dt><dd>{integrationReasonLabel(hold.code)}</dd>
      <dt>固定候选</dt><dd>{current ? <><code>{short(candidate.commit)}</code> · v{candidate.version}</> : '版本不一致，待刷新核验'}</dd>
      {intentID && current && <><dt>原发布意图</dt><dd><code>{intentID}</code></dd></>}
      <dt>最近一次尝试</dt><dd>{time(hold.last_attempt)}</dd>
      <dt>{retryLabel}</dt><dd>{time(hold.retry_at)}{!activeRecord && ' · 非当前执行计划'}</dd>
      <dt>累计尝试</dt><dd>{Number.isSafeInteger(hold.failures)&&hold.failures>=0 ? hold.failures : '尚未核对'}</dd>
    </dl>
    {hold.shared_repository && <div className="muted"><p>实际依赖：Center Git 共享仓库访问。本次候选仍依赖最新远端读取，不使用陈旧主线代替。</p>
      {issue ? <p>共享仓库：{integrationReasonLabel(issue.code)} 最近尝试 {time(issue.last_attempt)}；{activeRecord ? '共享依赖下次重试' : '上次记录的共享重试时间'} {time(issue.retry_at)}。</p> : <p>共享仓库当前诊断未返回；以本候选的已记录等待状态为准。</p>}
      <a href="#connection">打开中心网络与代理配置 →</a>
    </div>}
    <p className="muted">等待不会授权其他主机代传、扩大路径权限或关闭证书校验。正常等待由中心在原授权下处理；其他有资格的准备、验证和复审可继续调度，未核销的远端写入仍受单一落地保护。</p>
    <div className="actions">
      <button type="button" className="secondary" onClick={refresh}>重新读取最新中心状态</button>
      {surface==='task' && <a href={`#candidates?id=${encodeURIComponent(candidate.id)}`}>查看固定候选与对账证据 →</a>}
      {surface==='candidate' && <a href={`#tasks?id=${encodeURIComponent(candidate.task_id)}`}>查看原开发任务 →</a>}
    </div>
    <small>这里只读刷新或查看记录，不触发推送、合并、重做或重新授权；实际结果以中心核验为准。</small>
  </section>;
}
