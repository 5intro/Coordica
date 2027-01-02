import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { nodeSnapshot } from '../test/nodeSnapshot';
import { RunnerPRInspection } from './RunnerPRInspection';
import { validRunnerPRStatus, type RunnerPRStatus } from '../api/runnerPRInspection';

const node = nodeSnapshot.node.id, project = 'project_fixture';
const snapshot = { ...nodeSnapshot, workspace_access: { role:'node', node_id:node, project_id:project, capabilities:['read_own_receipts','read_assigned_tasks'] } };
const head = 'a'.repeat(40), base = 'b'.repeat(40);
const data: RunnerPRStatus = {
  node_id:node,project_id:project,enabled:true,project_paused:false,cards:[{
    id:'pr_fixture',node_id:node,summary:{repository_id:12,number:8,title:'Scoped draft',url:'https://github.com/example/repo/pull/8',
      head,base,head_branch:'feature',base_branch:'main',author_id:1,state:'open',draft:true,updated_at:'2027-01-01T00:00:00Z'},
    attempts:2,observation_head:'c'.repeat(40),observation_base:base,failure_code:'rate_limited',
    observation:{reviews:[{id:9,author_id:2,state:'APPROVED',commit:head}],comments:null,checks:null,legacy_statuses:0,changed_files:1}
  }]
};
function mock(value:unknown,status=200) {
  return new Response(JSON.stringify(value),{status,headers:{'Content-Type':'application/json'}});
}
afterEach(()=>vi.unstubAllGlobals());

describe('Runner own PR inspection',()=>{
  it('validates project, node, per-card binding and unique stable identity before rendering',()=>{
    expect(validRunnerPRStatus(data,node,project)).toBe(true);
    for(const rejected of [
      {...data,node_id:'other'}, {...data,project_id:'other'}, {...data,cards:[{...data.cards[0],node_id:'other'}]},
      {...data,cards:[{...data.cards[0],node_id:''}]}, {...data,cards:[data.cards[0],{...data.cards[0],id:'duplicate'}]},
    ]) expect(validRunnerPRStatus(rejected,node,project)).toBe(false);
  });
  it('reads only the scoped GET; labels draft, stale observations, rate limit and non-authoritative APPROVED',async()=>{
    const fetch=vi.fn().mockResolvedValue(mock(data));
    vi.stubGlobal('fetch',fetch);
    render(<RunnerPRInspection snapshot={snapshot} stale={false} navigate={vi.fn()}/>);
    expect(await screen.findByRole('heading',{name:/Scoped draft/})).toBeTruthy();
    expect(screen.getAllByText(/上一轮观察 · 当前提交未核验/).length).toBeGreaterThan(0);
    expect(screen.getByText(/GitHub 限流/)).toBeTruthy();
    expect(screen.getByText(/不是可信审查批准/)).toBeTruthy();
    expect(screen.getByRole('link').getAttribute('href')).toBe(data.cards[0].summary.url);
    expect(fetch).toHaveBeenCalledWith('/api/v1/local/pr-inspection/status',expect.objectContaining({headers:{Accept:'application/json'}}));
    expect(fetch.mock.calls.every(call=>!call[1].method || call[1].method==='GET')).toBe(true);
    expect(screen.queryByRole('button',{name:/合并|审查|返修/})).toBeNull();
  });
  it('displays only fresh advisory viewer and hides account when stale or unsupported',async()=>{
    const c=data.cards[0];
    const fresh={...data,cards:[{...c,viewer_current:true,observation_head:head,failure_code:undefined,observation:{...c.observation!,viewer_account_id:1}}]};
    const stale={...fresh,cards:[{...fresh.cards[0],viewer_current:false}]};
    const fetch=vi.fn().mockResolvedValueOnce(mock(fresh)).mockResolvedValueOnce(mock(stale));
    vi.stubGlobal('fetch',fetch);
    render(<RunnerPRInspection snapshot={snapshot} stale={false} navigate={vi.fn()}/>);
    expect(await screen.findByText(/与 PR 作者为同一账号/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button',{name:'刷新本机 PR 状态'}));
    expect(await screen.findByText(/本机巡检凭据对应账号：未知或已过期/)).toBeTruthy();
    expect(screen.queryByText(/与 PR 作者为同一账号/)).toBeNull();
  });
  it('hides observations after permission failure and disconnect; no foreign scope fallback',async()=>{
    const fetch=vi.fn().mockResolvedValueOnce(mock(data)).mockResolvedValueOnce(mock({code:'forbidden'},403));
    vi.stubGlobal('fetch',fetch);
    const view=render(<RunnerPRInspection snapshot={snapshot} stale={false} navigate={vi.fn()}/>);
    await screen.findByRole('heading',{name:/Scoped draft/});
    fireEvent.click(screen.getByRole('button',{name:'刷新本机 PR 状态'}));
    await screen.findByText(/本机无权读取 PR 巡检/);
    expect(screen.queryByText(/Scoped draft/)).toBeNull();
    view.rerender(<RunnerPRInspection snapshot={snapshot} stale navigate={vi.fn()}/>);
    expect(screen.getByText(/重连后自动核验当前归属/)).toBeTruthy();
    view.rerender(<RunnerPRInspection snapshot={nodeSnapshot} stale={false} navigate={vi.fn()}/>);
    expect(screen.queryByRole('region',{name:'本机 PR 巡检'})).toBeNull();
    expect(fetch).toHaveBeenCalledTimes(2);
  });
  it('rejects wrong card identity and suppresses arbitrary URLs; legacy endpoint absence is harmless',async()=>{
    const fetch=vi.fn().mockResolvedValueOnce(mock({...data,cards:[{...data.cards[0],node_id:'wrong'}]}))
      .mockResolvedValueOnce(mock({...data,cards:[{...data.cards[0],summary:{...data.cards[0].summary,url:'https://evil.example/'}}]}))
      .mockResolvedValueOnce(mock({},404));
    vi.stubGlobal('fetch',fetch);
    render(<RunnerPRInspection snapshot={snapshot} stale={false} navigate={vi.fn()}/>);
    await screen.findByText(/无法核对本机 PR 记录/);
    expect(screen.queryByText(/Scoped draft/)).toBeNull();
    fireEvent.click(screen.getByRole('button',{name:'刷新本机 PR 状态'}));
    await screen.findByText(/GitHub 原文链接不可核实/);
    expect(screen.queryByRole('link')).toBeNull();
    fireEvent.click(screen.getByRole('button',{name:'刷新本机 PR 状态'}));
    await screen.findByText(/此版本尚未提供本机 PR 巡检/);
    expect(screen.queryByText(/Scoped draft/)).toBeNull();
    await waitFor(()=>expect(fetch).toHaveBeenCalledTimes(3));
  });
});
