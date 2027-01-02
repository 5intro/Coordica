import {fireEvent,render,screen,within} from '@testing-library/react';
import {describe,expect,it,vi} from 'vitest';
import type {Candidate,Snapshot,Task} from '../api.generated';
import {ApiClient} from '../api/client';
import {centerSnapshot} from '../test/connectionInfo';
import {localTask,localRun} from '../test/nodeSnapshot';
import {Candidates} from './Candidates';
import {Tasks} from './Tasks';
import {decisionRecords} from './management';
import type {IntegrationHoldProjection} from './integrationHoldModel';

const fixed:Candidate={
  id:'candidate-wait',version:7,task_id:localTask.id,source_run_id:localRun.id,authorization_version:1,policy_version:1,
  baseline_version:1,baseline_digest:'fixture',base:'fixed-base',head:'member-head',main:'main-old',commit:'a'.repeat(40),
  state:'ready_to_land',detail:'unsafe transport detail token=fixture-secret',protected:false,approved_commit:'',
  checks:[],created_at:'2026-10-11T05:00:00Z',
};
const task:Task={...localTask,current_candidate_id:fixed.id,current_run_id:'',reserved_seconds:0,state:'awaiting_integration',hold_reason:''};
const hold:IntegrationHoldProjection={
  candidate_id:fixed.id,candidate_version:7,commit:fixed.commit,stage:'pre_intent_query',code:'tls',
  message:'https://credential:fixture-secret@private-host.local/repo /private/runner',
  last_attempt:'2026-10-11T05:01:00Z',retry_at:'2026-10-11T05:03:00Z',failures:2,shared_repository:true,
};
type CandidateWithHold=Candidate & {integration_hold:IntegrationHoldProjection};
const candidateWith=(h:IntegrationHoldProjection=hold,c:Candidate=fixed):CandidateWithHold=>({...c,integration_hold:h});
const snapshotWith=(c:CandidateWithHold=candidateWith(),t:Task=task):Snapshot=>({
  ...centerSnapshot,candidates:[c],tasks:[t],runs:[],
  repository_network_issue:{stage:'candidate_prepare',code:'tls',message:'Git TLS 证书验证失败。',failures:2,last_attempt:hold.last_attempt,retry_at:hold.retry_at},
});
const client=new ApiClient('fixture');
const renderCandidate=(snapshot:Snapshot,refresh:()=>void=vi.fn(),snapshotStale=false)=><Candidates snapshot={snapshot} client={client} refresh={refresh} snapshotStale={snapshotStale}/>;

describe('P1-17 candidate wait records and safe reconciliation',()=>{
  it('shows a redacted main-read wait, shared dependency and retry times in candidate and task pools without adding a decision',()=>{
    const snapshot=snapshotWith();
    const refresh=vi.fn();
    const write=vi.spyOn(client,'write');
    try{
      const view=render(renderCandidate(snapshot,refresh));
      const panel=within(screen.getByRole('region',{name:'发布等待与对账'}));
      expect(panel.getByText('落地主线读取失败')).toBeTruthy();
      expect(panel.getByText(/本次读取远端主线失败，未因该次读取发起新的落地推送或合并/)).toBeTruthy();
      expect(panel.getByText(/不能冒充最新主线/)).toBeTruthy();
      expect(panel.getByText(/实际依赖：Center Git 共享仓库访问/)).toBeTruthy();
      expect(panel.getByText(/共享依赖下次重试/)).toBeTruthy();
      expect(panel.getByText('最近一次尝试')).toBeTruthy();
      expect(panel.getByText('下一次自动重试')).toBeTruthy();
      expect(panel.getAllByText(/Git TLS 证书验证失败；核对系统时间/)).toBeTruthy();
      expect(screen.queryByText(/fixture-secret|private-host|private\/runner/)).toBeNull();
      expect(within(screen.getByRole('region',{name:'候选列表'})).getByText(/落地主线读取失败 · 下一次重试.对账/)).toBeTruthy();
      expect(decisionRecords(snapshot)).toHaveLength(0);
      fireEvent.click(panel.getByRole('button',{name:'重新读取最新中心状态'}));
      expect(refresh).toHaveBeenCalledTimes(1);
      expect(write).not.toHaveBeenCalled();
      view.unmount();
      render(<Tasks snapshot={snapshot} client={client} refresh={refresh}/>);
      expect(within(screen.getByRole('region',{name:'任务列表'})).getByText(/落地主线读取失败 · 下一次重试.对账/)).toBeTruthy();
      expect(screen.getByRole('region',{name:'发布等待与对账'})).toBeTruthy();
      expect(screen.getByRole('link',{name:'查看固定候选与对账证据 →'}).getAttribute('href')).toBe('#candidates?id='+fixed.id);
      expect(write).not.toHaveBeenCalled();
    }finally{write.mockRestore();}
  });
  it('distinguishes a known pre-intent gate from failed latest-main reading',()=>{
    render(renderCandidate(snapshotWith(candidateWith({...hold,stage:'pre_intent_gate',code:'waiting_gate',shared_repository:false}))));
    const panel=within(screen.getByRole('region',{name:'发布等待与对账'}));
    expect(panel.getByText('落地前置门禁等待')).toBeTruthy();
    expect(panel.getByText(/本次尚未发起落地推送或合并请求/)).toBeTruthy();
    expect(panel.queryByText(/本次读取远端主线失败/)).toBeNull();
    expect(panel.queryByText(/实际依赖：Center Git/)).toBeNull();
  });
  it('explains a different candidate publication barrier without assigning its unknown remote result to this candidate',()=>{
    render(renderCandidate(snapshotWith(candidateWith({...hold,stage:'pre_intent_gate',code:'publication_barrier',shared_repository:false}))));
    const panel=within(screen.getByRole('region',{name:'发布等待与对账'}));
    expect(panel.getByText(/另一发布意图的远端结果尚未核对；当前候选未发起新写入/)).toBeTruthy();
    expect(panel.queryByText('远端写入结果未知')).toBeNull();
  });
  it('preserves remote-write uncertainty, shows original intent, and prevents generic sync or resume replay',()=>{
    const pr = {number:7,url:'https://github.com/example/repo/pull/7',branch:'coordica/task',head:fixed.commit,base:fixed.main,
      state:'merged',ci:'success',review:'approved',checks:[],reviews:[],merge_commit:'m'.repeat(40),merge_ready:false,detail:'unsafe PR detail token=fixture-secret',synced_at:hold.last_attempt};
    const unknown = candidateWith({...hold,stage:'remote_write_unknown',intent_id:'intent_existing',code:'unconfirmed_remote',shared_repository:false},{...fixed,state:'reconciling',pull_request:pr});
    const snapshot=snapshotWith(unknown,{...task,hold_reason:'human_decision'});
    const refresh=vi.fn();
    const write=vi.spyOn(client,'write');
    try {
      const view=render(renderCandidate(snapshot,refresh));
      const panel=within(screen.getByRole('region',{name:'发布等待与对账'}));
      expect(panel.getByText('远端写入结果未知')).toBeTruthy();
      expect(panel.getByText('intent_existing')).toBeTruthy();
      expect(panel.getByText(/既有远端写入尚无确切结果；按原发布意图核对实际版本/)).toBeTruthy();
      expect(panel.getByText('下一次自动对账')).toBeTruthy();
      expect(panel.getByText(/只核对远端主线及对应 PR，不重新推送或重复合并/)).toBeTruthy();
      const prPanel=within(screen.getByRole('region',{name:'GitHub 合并状态'}));
      expect(prPanel.getByText('上次记录：已合并')).toBeTruthy();
      expect(prPanel.getByText(/不代表本次落地已核实/)).toBeTruthy();
      expect(prPanel.queryByRole('button',{name:'同步 PR 状态'})).toBeNull();
      expect(screen.queryByText(/fixture-secret/)).toBeNull();
      fireEvent.click(panel.getByRole('button',{name:'重新读取最新中心状态'}));
      expect(write).not.toHaveBeenCalled();
      view.unmount();
      render(<Tasks snapshot={snapshot} client={client} refresh={refresh}/>);
      const resume=screen.getByRole('button',{name:'恢复'}) as HTMLButtonElement;
      expect(resume.disabled).toBe(true);
      fireEvent.click(resume);
      expect(write).not.toHaveBeenCalled();
    }finally{write.mockRestore();}
  });
  it('renders exact durable reconciliation observations and links only current affected candidates',()=>{
    const unknown=candidateWith({...hold,stage:'remote_write_unknown',code:'unconfirmed_remote',intent_id:'op_exact',publication:{
      expected_commit:'b'.repeat(40),desired_commit:'a'.repeat(40),observed_commit:'b'.repeat(40),
      observed_at:hold.last_attempt,last_reconcile_at:hold.last_attempt,reconcile_attempts:4,push_attempts:1
    }},{...fixed,state:'reconciling'});
    const next={...fixed,id:'candidate-other',commit:'c'.repeat(40)};
    const other=candidateWith({...hold,candidate_id:next.id,commit:next.commit,stage:'pre_intent_gate',code:'publication_barrier',blocking_candidate_id:unknown.id},next);
    render(renderCandidate({...snapshotWith(unknown),candidates:[unknown,other]}));
    const panel=within(screen.getByRole('region',{name:'发布等待与对账'}));
    expect(panel.getByText('op_exact')).toBeTruthy();
    expect(panel.getByText('预期主线提交')).toBeTruthy();
    expect(panel.getByText('目标候选提交')).toBeTruthy();
    expect(panel.getByText('最近成功读取的远端提交')).toBeTruthy();
    expect(panel.getByText('对账尝试次数').nextElementSibling?.textContent).toBe('4');
    expect(panel.getByText('记录的推送尝试次数').nextElementSibling?.textContent).toBe('1');
    expect(panel.getByRole('link',{name:/ccccccc/}).getAttribute('href')).toBe('#candidates?id='+next.id);
  });
  it('does not infer current publication permission from a stale or mismatched record',()=>{
    const old=candidateWith({...hold,candidate_version:5,stage:'remote_write_unknown',code:'opaque-secret-string',intent_id:'https://private-host/token'});
    const view=render(renderCandidate(snapshotWith(old)));
    const panel=within(screen.getByRole('region',{name:'发布等待与对账'}));
    expect(panel.getByRole('status').textContent).toContain('仅保留证据');
    expect(panel.getByText('版本不一致，待刷新核验')).toBeTruthy();
    expect(panel.getByText('记录中的原计划时间')).toBeTruthy();
    expect(panel.queryByText('下一次自动对账')).toBeNull();
    expect(panel.queryByText(/opaque-secret-string|private-host/)).toBeNull();
    expect(within(screen.getByRole('region',{name:'候选列表'})).getByText('集成等待记录版本待核对')).toBeTruthy();
    view.rerender(renderCandidate(snapshotWith(candidateWith()),vi.fn(),true));
    expect(screen.getByRole('region',{name:'发布等待与对账'})).toBeTruthy();
    expect(within(screen.getByRole('region',{name:'发布等待与对账'})).getByRole('status').textContent).toContain('仅保留证据');
  });
});
