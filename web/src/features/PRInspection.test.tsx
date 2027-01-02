import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ApiClient } from '../api/client';
import { centerSnapshot } from '../test/connectionInfo';
import { PRInspectionPane } from './PRInspection';

it('keeps PR inspection opt-in, shows stale evidence and binds only observation',async()=>{
  const client=new ApiClient('token');
  const stamp='2027-01-01T00:00:00Z';
  const oldRound={head:'a'.repeat(40),base:'b'.repeat(40),observed_at:stamp,source:'center',reviews:[{id:1,author_id:8,state:'APPROVED',commit:'a'.repeat(40),url:'https://github.com/owner/repo/pull/9#pullrequestreview-1'}],comments:[],checks:[],changed_files:['src/foo.ts'],thread_resolution_verified:false};
  const card={id:'pr_test',version:2,summary:{number:9,url:'https://github.com/owner/repo/pull/9',title:'普通 PR',head:'c'.repeat(40),base:'b'.repeat(40),head_branch:'member/branch',base_branch:'main',author_id:7,state:'open',draft:false,updated_at:stamp},latest_round:oldRound,evidence_failure:'network_or_response_failure'};
  const config={project_id:'project',version:2,enabled:true,interval_seconds:300,repository:'owner/repo',last_success:stamp};
  const status={config,cards:[card],adapter_configured:true,project_paused:false};
  const read=vi.spyOn(client,'read').mockImplementation(async path=>path==='/pr-inspection'?status:{card,rounds:[oldRound],bindings:[]} as never);
  const write=vi.spyOn(client,'write').mockResolvedValue(card);
  const node={id:'node_1',name:'节点一',revoked:false};
  render(<PRInspectionPane client={client} snapshot={{...centerSnapshot,nodes:[node as never]}}/>);
  expect(read).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button',{name:'打开项目 PR 巡检（只读观测）'}));
  fireEvent.click(await screen.findByRole('button',{name:'#9 · 普通 PR'}));
  expect(await screen.findByText('已有观察属于旧提交或旧基线；当前提交未核验。')).toBeTruthy();
  expect(screen.getAllByText(/本轮未核验 GitHub 线程解决状态/).length).toBeGreaterThan(0);
  fireEvent.change(screen.getByLabelText('主责节点（只读归属）'),{target:{value:'node_1'}});
  fireEvent.change(screen.getByLabelText('确认原因'),{target:{value:'明确负责人'}});
  fireEvent.click(screen.getByRole('button',{name:'确认归属（不改变任务授权）'}));
  await waitFor(()=>expect(write).toHaveBeenCalledWith('/pr-inspection/pr_test/bind',{expected_version:2,node_id:'node_1',task_id:'',reason:'明确负责人'}));
  expect(screen.queryByRole('button',{name:/合并|推送|返修任务/})).toBeNull();
});
