import type { Candidate, TestExecution } from '../api.generated';
import { ApiClient } from '../api/client';
import { Feedback, time } from '../components/ui';
import { useAction } from '../hooks/useAction';
import { integrationHold } from './integrationHoldModel';

const ciLabel = (value: string) => ({ success: '通过', failure: '失败', pending: '等待检查' }[value] ?? '尚未核对');
const reviewLabel = (value: string) => ({ approved: '已批准', changes_requested: '要求修改', none: '暂无评审记录', pending: '等待评审', commented: '已评论', dismissed: '已撤销' }[value] ?? value);
function safeGitHubURL(value: string) {
  try { const url = new URL(value); return url.protocol === 'https:' && url.hostname === 'github.com' && !url.username && !url.password ? url.href : undefined; } catch { return undefined; }
}

export function PullRequestStatus({ candidate, client, refresh, stale=false }: { candidate: Candidate; client: ApiClient; refresh: () => void; stale?: boolean }) {
  const action = useAction(refresh);
  const waiting = Boolean(integrationHold(candidate));
  const syncWait = waiting || ['landing','reconciling'].includes(candidate.state);
  const pr = candidate.pull_request;
  if (!pr) return null;
  const current = pr.head === candidate.commit;
  const url = safeGitHubURL(pr.url);
  const landedReceipt = current && candidate.state === 'landed' && pr.state === 'merged' && Boolean(pr.merge_commit);
  const ci = landedReceipt && pr.ci === 'pending' && !pr.checks?.length ? '合并回执未附检查结果' : ciLabel(pr.ci);
  const review = landedReceipt && pr.review === 'pending' && !pr.reviews?.length ? '合并回执未附评审结论' : reviewLabel(pr.review);
  return <section className="detail-section" aria-label="GitHub 合并状态">
    <div className="subheading"><h3>{pr.number ? `PR #${pr.number}` : 'GitHub PR'}</h3>{url && <a href={url} target="_blank" rel="noreferrer">在 GitHub 查看</a>}</div>
    <dl className="facts">
      <dt>PR</dt><dd>{waiting && '上次记录：'}{({ open: '进行中', closed: '已关闭', merged: '已合并' }[pr.state] ?? '等待同步')}{!current && ' · 历史版本'}</dd>
      <dt>CI</dt><dd>{waiting && '上次记录：'}{ci}</dd>
      <dt>GitHub 评审</dt><dd>{waiting && '上次记录：'}{review}</dd>
      <dt>同步时间</dt><dd>{time(pr.synced_at)}</dd>
    </dl>
    {!waiting && pr.detail && <p className="hold preserve-lines">{pr.detail}</p>}
    {syncWait && <p className="muted">以上为上次保存的 PR 事实，不代表本次落地已核实。候选正在等待或核对既有发布结果；不触发新的 PR 同步操作，请刷新中心状态。</p>}
    {!syncWait && pr.number > 0 && !['landed', 'invalidated', 'cancelled', 'rejected'].includes(candidate.state) && <button className="secondary" disabled={action.busy || stale} onClick={() => void action.execute(() => client.write<Candidate>(`/candidates/${encodeURIComponent(candidate.id)}/sync`, { expected_version: candidate.version }), '已请求同步 PR。')}>同步 PR 状态</button>}
    <Feedback {...action} />
    {!!pr.external_reviews?.length && <details><summary>外部审查</summary>{pr.external_reviews.map((review) => <div className="settings-row" key={`${review.provider}/${review.kind}`}>
      <span>{review.kind === 'security_review' ? '安全审查' : '代码审查'}</span><span>{ciLabel(review.state)}{review.commit !== candidate.commit && ' · 历史版本'}</span>
      {safeGitHubURL(review.url) && <a href={safeGitHubURL(review.url)} target="_blank" rel="noreferrer">查看报告</a>}
    </div>)}</details>}
    {!!pr.checks?.length && <details><summary>CI 检查 · {pr.checks.length}</summary>{pr.checks.map((check, index) => <div className="settings-row" key={`${check.app_id}/${check.name}/${index}`}><span>{check.name}</span><span>{ciLabel(check.state)}</span>{current&&check.id&&check.app_id>0&&check.name!=='coordica/review'&&['success','failure'].includes(check.state)&&<button className="secondary" disabled={stale||action.busy} onClick={()=>void action.execute(()=>client.write<TestExecution>(`/candidates/${encodeURIComponent(candidate.id)}/ci-reference`,{expected_version:candidate.version,expected_commit:candidate.commit,check_id:check.id,app_id:check.app_id,context:check.name}),'已将该固定提交的外部 CI 检查作为独立引用保存；不替代本地验证。')}>引用为测试证据</button>}</div>)}</details>}
    {!!pr.reviews?.length && <details><summary>GitHub 评审记录</summary>{pr.reviews.map((review) => <div className="settings-row" key={review.id}><span>{review.author}</span><span>{reviewLabel(review.state.toLowerCase())}{review.commit !== candidate.commit && ' · 历史版本'}</span></div>)}</details>}
  </section>;
}
